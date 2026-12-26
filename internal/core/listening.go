package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"deviceshare/internal/discovery"
)

// ListenAuto receives on whichever private network the device is using, once
// the person has turned receiving on. Until then no peer port is open.
const ListenAuto = "auto"

const (
	listenRecheck = 3 * time.Second
	maxListenNets = 64
)

// ListeningSettings is one switch. Which networks that means is not something
// a person should have to know.
type ListeningSettings struct {
	Asked bool `json:"asked"`
	On    bool `json:"on"`
}

type localNetwork struct {
	Kind      string // lan or mesh
	Interface string
	Address   string
	Prefix    netip.Prefix
}

type listeningView struct {
	Asked bool `json:"asked"`
	On    bool `json:"on"`
	// Reachable is false while receiving is on but there is no network.
	Reachable bool `json:"reachable"`
	Fixed     bool `json:"fixed,omitempty"` // started on one address by hand
}

// Replaced in tests, and by platforms where the app must supply addresses.
var localNetworks = systemNetworks

// systemNetworks lists assigned private addresses. Public addresses, mobile
// data, virtual bridges and other VPNs are never used.
func systemNetworks() ([]localNetwork, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []localNetwork
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := link.Addrs()
		if err != nil {
			continue
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil {
				continue
			}
			if n, ok := describeNetwork(link.Name, link.Flags&net.FlagPointToPoint != 0, prefix); ok && len(out) < maxListenNets {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

func describeNetwork(name string, pointToPoint bool, prefix netip.Prefix) (localNetwork, bool) {
	ip, lower := prefix.Addr().Unmap(), strings.ToLower(name)
	for _, skip := range []string{"rmnet", "pdp_ip", "ccmni", "wwan", "docker", "br-", "veth", "tap", "virbr", "vmnet", "vboxnet", "bridge", "awdl", "llw"} {
		if strings.HasPrefix(lower, skip) {
			return localNetwork{}, false
		}
	}
	tunnel := pointToPoint || strings.HasPrefix(lower, "tailscale") || strings.HasPrefix(lower, "utun") || strings.HasPrefix(lower, "tun")
	n := localNetwork{Kind: "lan", Interface: name, Address: ip.String(), Prefix: netip.PrefixFrom(ip, prefix.Bits()).Masked()}
	if ip.Is4() && tunnel && pairingMeshRange.Contains(ip) {
		n.Kind = "mesh"
		return n, true
	}
	return n, ip.Is4() && !tunnel && ip.IsPrivate()
}

type openListener struct {
	network   localNetwork
	address   string
	server    *http.Server
	discovery *discovery.ScopedDiscovery
}

// autoListener keeps one peer listener open per assigned private address.
type autoListener struct {
	followMu sync.Mutex // serialize settings and interface snapshots
	mu       sync.Mutex
	open     map[string]*openListener // by IP address
	label    string
	serve    func() *http.Server
}

func (a *autoListener) run(ctx context.Context, d *daemon) {
	tick := time.NewTicker(listenRecheck)
	defer tick.Stop()
	defer a.reconcile(ctx, nil)
	for {
		a.follow(ctx, d)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// follow opens and closes listeners as networks come and go.
func (a *autoListener) follow(ctx context.Context, d *daemon) {
	a.followMu.Lock()
	defer a.followMu.Unlock()
	d.mu.Lock()
	on := d.data.Config.Listening.On
	d.mu.Unlock()
	if !on {
		a.reconcile(ctx, nil)
	} else if networks, err := localNetworks(); err == nil {
		a.reconcile(ctx, networks)
	}
}

func (a *autoListener) setLabel(ctx context.Context, label string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.label == label {
		return
	}
	a.label = label
	for _, l := range a.open {
		if l.network.Kind == "lan" && l.discovery != nil {
			l.discovery.Stop()
			l.discovery, _ = discovery.StartScopedDiscovery(ctx, a.label, l.address, l.network.Interface)
		}
	}
}

func (a *autoListener) reconcile(ctx context.Context, want []localNetwork) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for ip, l := range a.open {
		if !slices.ContainsFunc(want, func(n localNetwork) bool { return n == l.network }) {
			l.discovery.Stop()
			_ = l.server.Close()
			delete(a.open, ip)
		}
	}
	for _, n := range want {
		l := a.open[n.Address]
		if l == nil {
			// The usual port lets devices find each other without a lookup.
			ln, err := net.Listen("tcp", net.JoinHostPort(n.Address, strconv.Itoa(discovery.DefaultTailscalePeerPort)))
			if err != nil {
				if ln, err = net.Listen("tcp", net.JoinHostPort(n.Address, "0")); err != nil {
					continue
				}
			}
			l = &openListener{network: n, address: ln.Addr().String(), server: a.serve()}
			a.open[n.Address] = l
			go l.server.ServeTLS(ln, "", "")
		}
		if n.Kind == "lan" && (l.discovery == nil || !l.discovery.Status().Advertising) {
			l.discovery.Stop()
			// Not available on every platform. Pairing by code still works.
			l.discovery, _ = discovery.StartScopedDiscovery(ctx, a.label, l.address, n.Interface)
		}
	}
}

// peerAddresses lists where paired devices can reach this one, nearest first.
func (d *daemon) peerAddresses() []string {
	if d.auto == nil {
		return []string{d.fixedAddress}
	}
	d.auto.mu.Lock()
	defer d.auto.mu.Unlock()
	open := make([]*openListener, 0, len(d.auto.open))
	for _, l := range d.auto.open {
		open = append(open, l)
	}
	slices.SortFunc(open, func(x, y *openListener) int {
		return strings.Compare(x.network.Kind+x.address, y.network.Kind+y.address)
	})
	out := make([]string, len(open))
	for i, l := range open {
		out[i] = l.address
	}
	return out
}

func (d *daemon) selfAddress() string {
	if all := d.peerAddresses(); len(all) > 0 {
		return all[0]
	}
	return "127.0.0.1:0"
}

// discoveryStatus merges the listeners into the one view clients expect.
func (d *daemon) discoveryStatus() discovery.ScopedStatus {
	if d.auto == nil {
		return d.scopedDiscovery.Status()
	}
	d.auto.mu.Lock()
	defer d.auto.mu.Unlock()
	out := (*discovery.ScopedDiscovery)(nil).Status()
	for _, l := range d.auto.open {
		if l.discovery == nil {
			continue
		}
		s := l.discovery.Status()
		out.Enabled, out.Advertising = true, out.Advertising || s.Advertising
		out.Interface, out.LastScan = s.Interface, s.LastScan
		out.Candidates = append(out.Candidates, s.Candidates...)
	}
	slices.SortFunc(out.Candidates, func(x, y discovery.Candidate) int {
		return strings.Compare(x.Name+"\x00"+x.Address, y.Name+"\x00"+y.Address)
	})
	return out
}

func (d *daemon) listeningView() listeningView {
	if d.auto == nil {
		ip := net.ParseIP(strings.SplitN(d.fixedAddress, ":", 2)[0])
		on := ip == nil || !ip.IsLoopback()
		return listeningView{Asked: true, On: on, Reachable: on, Fixed: true}
	}
	reachable := len(d.peerAddresses()) > 0
	d.mu.Lock()
	defer d.mu.Unlock()
	settings := d.data.Config.Listening
	return listeningView{Asked: settings.Asked, On: settings.On, Reachable: reachable}
}

func (d *daemon) controlListening(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var q struct {
			On bool `json:"on"`
		}
		if !decode(w, r, &q) {
			return
		}
		if d.auto == nil {
			http.Error(w, "this device was started on one fixed address", http.StatusConflict)
			return
		}
		if err := d.saveListening(ListeningSettings{Asked: true, On: q.On}); err != nil {
			http.Error(w, "could not save the setting", http.StatusInternalServerError)
			return
		}
		d.auto.follow(d.runCtx, d)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	emit(w, d.listeningView())
}

func (d *daemon) saveListening(next ListeningSettings) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	old := d.data.Config.Listening
	d.data.Config.Listening = next
	if err := d.save(); err != nil {
		d.data.Config.Listening = old
		return err
	}
	return nil
}

// peerTLS accepts any device that proves it holds its certificate's key.
// Every request then passes servePeer, which lets a device that is not
// paired ask to pair and nothing else.
func (d *daemon) peerTLS() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, ClientAuth: tls.RequireAnyClientCert,
		SessionTicketsDisabled: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if err := validCert(raw); err != nil {
				return err
			}
			d.mu.Lock()
			defer d.mu.Unlock()
			if _, blocked := d.data.BlockedPeers[fingerprint(raw[0])]; blocked {
				return errors.New("blocked peer certificate")
			}
			return nil
		}}
}
