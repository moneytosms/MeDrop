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

// ListenAuto receives on every network the user has approved and nowhere
// else. Before the first approval no peer port is open.
const ListenAuto = "auto"

const (
	listenRecheck   = 3 * time.Second
	maxListenNets   = 64
	meshNetworkName = "100.64.0.0/10"
)

// ListeningSettings remembers which networks this device may receive on.
// A network is known by its address range, so two networks that use the same
// range count as one.
type ListeningSettings struct {
	Asked    bool     `json:"asked"`
	Networks []string `json:"networks,omitempty"`
}

type localNetwork struct {
	Kind      string `json:"kind"` // lan, tailscale or vpn
	Interface string `json:"interface"`
	Network   string `json:"network"`
	Address   string `json:"address"`
	Allowed   bool   `json:"allowed"`
}

type listeningView struct {
	Auto     bool           `json:"auto"`
	Asked    bool           `json:"asked"`
	On       bool           `json:"on"`
	Networks []localNetwork `json:"networks"`
}

// Replaced in tests, and by platforms where the app must supply addresses.
var localNetworks = systemNetworks

// systemNetworks lists assigned private addresses. Public addresses, mobile
// data and virtual bridges are never offered.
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
	for _, skip := range []string{"rmnet", "pdp_ip", "ccmni", "wwan", "docker", "br-", "veth", "virbr", "vmnet", "vboxnet", "bridge", "awdl", "llw"} {
		if strings.HasPrefix(lower, skip) {
			return localNetwork{}, false
		}
	}
	tunnel := pointToPoint || strings.HasPrefix(lower, "tailscale") || strings.HasPrefix(lower, "utun") || strings.HasPrefix(lower, "tun")
	n := localNetwork{Kind: "lan", Interface: name, Address: ip.String()}
	switch {
	case !ip.Is4():
		return localNetwork{}, false
	case pairingMeshRange.Contains(ip) && tunnel:
		n.Kind, n.Network = "tailscale", meshNetworkName
	case ip.IsPrivate():
		if tunnel {
			n.Kind = "vpn"
		}
		n.Network = prefix.Masked().String()
	default:
		return localNetwork{}, false
	}
	return n, true
}

func validListenNetwork(s string) bool {
	p, err := netip.ParsePrefix(s)
	return err == nil && p.Masked().String() == s && p.Addr().Is4() && (p.Addr().IsPrivate() || s == meshNetworkName)
}

type openListener struct {
	network   localNetwork
	address   string
	server    *http.Server
	discovery *discovery.ScopedDiscovery
}

// autoListener keeps one peer listener open per approved, assigned address.
type autoListener struct {
	mu    sync.Mutex
	open  map[string]*openListener // by IP address
	kick  chan struct{}
	label string
	serve func() *http.Server
}

func (a *autoListener) recheck() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

func (a *autoListener) run(ctx context.Context, d *daemon) {
	tick := time.NewTicker(listenRecheck)
	defer tick.Stop()
	defer a.reconcile(ctx, nil)
	for {
		if networks, err := localNetworks(); err == nil {
			a.reconcile(ctx, d.approvedNetworks(networks))
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-a.kick:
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
			// The usual port lets Tailscale devices be reached by name alone.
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

func (d *daemon) approvedNetworks(networks []localNetwork) []localNetwork {
	d.mu.Lock()
	allowed := slices.Clone(d.data.Config.Listening.Networks)
	d.mu.Unlock()
	var out []localNetwork
	for _, n := range networks {
		if n.Allowed = slices.Contains(allowed, n.Network); n.Allowed {
			out = append(out, n)
		}
	}
	return out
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
	v := listeningView{Auto: d.auto != nil, Networks: []localNetwork{}}
	if d.auto == nil {
		ip := net.ParseIP(strings.SplitN(d.fixedAddress, ":", 2)[0])
		v.Asked, v.On = true, ip == nil || !ip.IsLoopback()
		return v
	}
	v.On = len(d.peerAddresses()) > 0
	d.mu.Lock()
	settings := d.data.Config.Listening
	allowed := slices.Clone(settings.Networks)
	d.mu.Unlock()
	v.Asked = settings.Asked
	networks, _ := localNetworks()
	for _, n := range networks {
		n.Allowed = slices.Contains(allowed, n.Network)
		v.Networks = append(v.Networks, n)
	}
	return v
}

func (d *daemon) controlListening(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var q ListeningSettings
		if !decode(w, r, &q) {
			return
		}
		if d.auto == nil {
			http.Error(w, "this device was started on one fixed address", http.StatusConflict)
			return
		}
		slices.Sort(q.Networks)
		q.Networks = slices.Compact(q.Networks)
		if len(q.Networks) > maxListenNets || slices.ContainsFunc(q.Networks, func(s string) bool { return !validListenNetwork(s) }) {
			http.Error(w, "invalid network", http.StatusBadRequest)
			return
		}
		q.Asked = true
		if err := d.saveListening(q); err != nil {
			http.Error(w, "could not save networks", http.StatusInternalServerError)
			return
		}
		networks, _ := localNetworks()
		d.auto.reconcile(d.runCtx, d.approvedNetworks(networks))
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
