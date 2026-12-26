package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/remote"
)

// Paired devices on different networks reach each other through a direct
// connection that internal/remote makes. This file keeps the switch and the
// pair secrets, and runs that connection for as long as the engine runs.
const (
	remoteFileName  = "remote.json"
	remoteTick      = time.Second
	remoteNetworks  = 3 * time.Second // between looks at the network
	remoteSleepGap  = 20 * time.Second
	remotePairLimit = 1024
)

type remoteState struct {
	mu     sync.Mutex // taken after d.mu, never before it
	saved  remoteFile
	node   *remote.Node
	kick   chan struct{}
	met    map[string]time.Time // when to talk about the pair secret again
	probed map[string]time.Time // when a device last answered over the internet
}

// remoteFile is private state like the identity key: owner-only, never part
// of any answer.
type remoteFile struct {
	Off   bool              `json:"off,omitempty"`
	Pairs map[string]string `json:"pairs,omitempty"` // pinned identity to secret
}

// remoteView tells whether paired devices can reach this one over the internet.
type remoteView struct {
	On    bool   `json:"on"`
	State string `json:"state"` // off, connecting, ready or blocked
}

// remoteOptions is replaced in tests, which must never call public servers.
var remoteOptions = func(d *daemon) (remote.Options, bool) {
	return remote.Options{}, !testing.Testing()
}

// remoteConfined is an engine that was told by hand where it may connect, or
// that only listens to this machine. It does not go around that.
func (d *daemon) remoteConfined() bool {
	return d.routePolicy.View().Active || d.auto == nil && !d.listeningView().On
}

func (d *daemon) remoteView() remoteView {
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	v := remoteView{On: !s.saved.Off, State: "off"}
	if v.On && s.node != nil {
		v.State = s.node.State()
	}
	return v
}

func (d *daemon) controlRemote(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var q struct {
			On *bool `json:"on"`
		}
		if !decode(w, r, &q) {
			return
		}
		if q.On == nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		if err := d.switchRemote(*q.On); err != nil {
			http.Error(w, "could not save the setting", http.StatusInternalServerError)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	emit(w, d.remoteView())
}

func (d *daemon) switchRemote(on bool) error {
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.saved.Off
	s.saved.Off = !on
	if err := d.saveRemoteLocked(); err != nil {
		s.saved.Off = old
		return err
	}
	if !on && s.node != nil {
		s.node.Stop() // everything is closed when this returns
		s.node = nil
	}
	d.kickRemoteLocked()
	return nil
}

func (d *daemon) kickRemoteLocked() {
	select {
	case d.remote.kick <- struct{}{}:
	default: // one is waiting already, or nothing runs
	}
}

func (d *daemon) saveRemoteLocked() error {
	raw, err := json.Marshal(d.remote.saved)
	if err != nil {
		return err
	}
	return writeIdentityFile(d.dir, remoteFileName, raw)
}

func (d *daemon) loadRemote() {
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kick = make(chan struct{}, 1)
	raw, err := os.ReadFile(filepath.Join(d.dir, remoteFileName))
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil || json.Unmarshal(raw, &s.saved) != nil {
		s.saved = remoteFile{Off: true} // it may have been switched off
	}
}

// remoteLoop follows the switch, receiving, the paired devices and the
// network. newServer makes the same server that listens on Wi-Fi.
func (d *daemon) remoteLoop(ctx context.Context, newServer func() *http.Server) {
	var running *remote.Node
	var server *http.Server
	var network string
	var looked time.Time
	shown := d.remoteView()
	tick := time.NewTicker(remoteTick)
	defer tick.Stop()
	for {
		node := d.followRemote(ctx)
		if node != running {
			if server != nil {
				_ = server.Close() // waits until the old node is done
			}
			running, server = node, nil
			if node != nil {
				server = d.remoteServer(newServer())
				network, looked = networkKey(), wallClock()
				serve := server
				d.background.Go(func() { _ = serve.ServeTLS(node, "", "") })
			}
		}
		if since := wallClock().Sub(looked); running != nil && (since >= remoteNetworks || since < 0) {
			looked = wallClock()
			// After sleep the network may look the same, but nothing is
			// connected any more.
			if key := networkKey(); key != network || since > remoteSleepGap {
				network = key
				running.NetworkChanged()
			}
		}
		if v := d.remoteView(); v != shown {
			shown = v
			d.wakeHome()
		}
		if ctx.Err() != nil {
			return // followRemote has stopped the node, and it was closed above
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		case <-d.remote.kick:
		}
	}
}

// wallClock runs on while the computer sleeps, unlike an ordinary time.Time.
func wallClock() time.Time { return time.Now().Round(0) }

// followRemote brings the node in line with the settings and returns it, or
// nil when there is to be none.
func (d *daemon) followRemote(ctx context.Context) *remote.Node {
	confined, receiving := d.remoteConfined(), d.listeningView().On
	opts, allowed := remoteOptions(d)
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &d.remote
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saved.Off || confined || !allowed || ctx.Err() != nil {
		if s.node != nil {
			s.node.Stop()
			s.node = nil
		}
		return nil
	}
	if s.node == nil {
		opts.Cert = d.cert
		if opts.Hosts == nil {
			opts.Hosts = remoteHosts
		}
		opts.OnLink, opts.OnHello = d.remoteLink, d.remoteHello
		s.node = remote.Start(opts)
	}
	pairs := map[string]remote.Secret{}
	for _, p := range d.data.Peers {
		if _, blocked := d.data.BlockedPeers[p.Fingerprint]; blocked {
			continue
		}
		if secret, ok := parseNonce(s.saved.Pairs[p.Fingerprint]); ok {
			pairs[p.Fingerprint] = secret
		}
	}
	s.node.SetPairs(pairs)
	s.node.SetAccept(receiving)
	return s.node
}

// remoteServer lets a stream act only as the device its connection belongs
// to, which already proved itself once.
func (d *daemon) remoteServer(srv *http.Server) *http.Server {
	srv.TLSConfig.GetConfigForClient = func(h *tls.ClientHelloInfo) (*tls.Config, error) {
		c, ok := h.Conn.(*remote.Conn)
		if !ok {
			return nil, errPairIdentity
		}
		cfg := d.peerTLS()
		check := cfg.VerifyPeerCertificate
		cfg.VerifyPeerCertificate = func(raw [][]byte, chains [][]*x509.Certificate) error {
			if err := check(raw, chains); err != nil {
				return err
			}
			if fingerprint(raw[0]) != c.Peer() {
				return errPairIdentity
			}
			return nil
		}
		return cfg, nil
	}
	return srv
}

// remoteHosts are the addresses a device on the same Wi-Fi could use.
// Virtual, VPN and Tailscale addresses are left out.
func remoteHosts() (out []netip.Prefix) {
	networks, err := localNetworks()
	if err != nil {
		return nil
	}
	for _, n := range networks {
		ip, err := netip.ParseAddr(n.Address)
		if n.Kind == "lan" && err == nil && len(out) < 4 {
			out = append(out, netip.PrefixFrom(ip, n.Prefix.Bits()))
		}
	}
	return out
}

// networkKey changes when this device moves to another network. Asking which
// address would be used sends nothing.
func networkKey() string {
	var parts []string
	for _, p := range remoteHosts() {
		parts = append(parts, p.String())
	}
	slices.Sort(parts)
	for _, to := range []string{"192.0.2.1:9", "[2001:db8::1]:9"} { // reserved for documentation
		if c, err := net.Dial("udp", to); err == nil {
			parts = append(parts, hostIP(c.LocalAddr().String()))
			c.Close()
		}
	}
	return strings.Join(parts, " ")
}
