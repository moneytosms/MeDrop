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
	listenRecheck          = time.Second
	announcerRetryInterval = 30 * time.Second
	maxListenNets          = 64
)

var (
	mobileMulticastMu        sync.RWMutex
	mobileMulticastAvailable = true
	activeAutoMu             sync.Mutex
	activeAuto               *autoListener
)

// SetMobileMulticastAvailable informs the engine whether OS multicast (such as
// Android's WifiManager.MulticastLock) is held. When false, the fast announce
// protocol skips multicast joins/sends and continues with subnet broadcast and
// unicast replies.
func SetMobileMulticastAvailable(available bool) {
	mobileMulticastMu.Lock()
	mobileMulticastAvailable = available
	mobileMulticastMu.Unlock()
	activeAutoMu.Lock()
	a := activeAuto
	activeAutoMu.Unlock()
	if a != nil {
		a.mu.Lock()
		ann := a.announcer
		a.mu.Unlock()
		if ann != nil {
			ann.SetMulticastAvailable(available)
		}
	}
}

func isMobileMulticastAvailable() bool {
	mobileMulticastMu.RLock()
	defer mobileMulticastMu.RUnlock()
	return mobileMulticastAvailable
}

// NotifyLocalNetworksChanged wakes the active autoListener immediately after
// the host OS supplies an updated network list (e.g. Android SetLocalNetworks).
func NotifyLocalNetworksChanged() {
	activeAutoMu.Lock()
	a := activeAuto
	activeAutoMu.Unlock()
	if a != nil && a.wakeCh != nil {
		select {
		case a.wakeCh <- struct{}{}:
		default:
		}
	}
}

// ListeningSettings is one switch. Which networks that means is not something
// a person should have to know.
type ListeningSettings struct {
	Asked bool `json:"asked"`
	On    bool `json:"on"`
}

type localNetwork struct {
	Kind      string // lan or mesh
	Interface string
	Index     int // optional host-supplied interface index (Android)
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
	// macOS Internet Sharing uses bridge100 (192.168.2.1 or 192.168.64.x).
	// Skip every other bridge* and all VM/container bridges.
	if strings.HasPrefix(lower, "bridge") && lower != "bridge100" {
		return localNetwork{}, false
	}
	for _, skip := range []string{"rmnet", "pdp_ip", "ccmni", "wwan", "docker", "br-", "veth", "tap", "virbr", "vmnet", "vboxnet", "awdl", "llw"} {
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

type tailnetNotifyListener struct {
	net.Listener
	onConn func(netip.Addr)
}

func (l tailnetNotifyListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err == nil && l.onConn != nil {
		if ap, perr := netip.ParseAddrPort(conn.RemoteAddr().String()); perr == nil {
			ip := ap.Addr().Unmap()
			if pairingMeshRange.Contains(ip) {
				l.onConn(ip)
			}
		}
	}
	return conn, err
}

// autoListener keeps one peer listener open per assigned private address.
type autoListener struct {
	followMu         sync.Mutex // serialize settings and interface snapshots
	mu               sync.Mutex
	open             map[string]*openListener // by IP address
	label            string
	serve            func() *http.Server
	onTailnetConn    func(netip.Addr)
	announcer        *discovery.Announcer
	announcerRetryAt time.Time
	lastNetworks     []localNetwork
	lastMode         string
	wakeCh           chan struct{}
}

func (a *autoListener) ensureAnnouncer(ctx context.Context, d *daemon) *discovery.Announcer {
	if ctx == nil || ctx.Err() != nil {
		return nil
	}
	now := time.Now()
	a.mu.Lock()
	if a.announcer != nil {
		ann := a.announcer
		a.mu.Unlock()
		return ann
	}
	if !a.announcerRetryAt.IsZero() && now.Before(a.announcerRetryAt) {
		a.mu.Unlock()
		return nil
	}
	a.announcerRetryAt = now.Add(announcerRetryInterval)
	a.mu.Unlock()

	mc := isMobileMulticastAvailable()
	ann, err := discovery.StartAnnouncer(ctx, discovery.AnnounceOptions{
		Multicast: &mc,
		OnEvent: func(ev discovery.AnnounceEvent) {
			d.onAnnounceEvent(ev)
		},
	})
	if err != nil {
		// Multicast/broadcast socket unavailable; keep running with DNS-SD and
		// scan, and retry again from follow() after announcerRetryInterval.
		return nil
	}
	a.mu.Lock()
	if a.announcer == nil {
		a.announcer = ann
		a.announcerRetryAt = time.Time{}
		a.mu.Unlock()
		return ann
	}
	existing := a.announcer
	a.mu.Unlock()
	ann.Stop()
	return existing
}

func (a *autoListener) fastCandidates() []discovery.Candidate {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	ann := a.announcer
	a.mu.Unlock()
	if ann == nil {
		return nil
	}
	return ann.Candidates()
}

func (a *autoListener) noteWindowOpen() {
	if a == nil {
		return
	}
	a.mu.Lock()
	ann, wakeCh := a.announcer, a.wakeCh
	a.mu.Unlock()
	if ann != nil {
		ann.NoteWindowOpen()
		return
	}
	select {
	case wakeCh <- struct{}{}: // follow starts it again
	default:
	}
}

func (a *autoListener) run(ctx context.Context, d *daemon) {
	a.mu.Lock()
	if a.wakeCh == nil {
		a.wakeCh = make(chan struct{}, 1)
	}
	a.onTailnetConn = d.noteTailnetConnection
	wakeCh := a.wakeCh
	a.mu.Unlock()

	activeAutoMu.Lock()
	activeAuto = a
	activeAutoMu.Unlock()
	defer func() {
		activeAutoMu.Lock()
		if activeAuto == a {
			activeAuto = nil
		}
		activeAutoMu.Unlock()
	}()

	defer func() {
		a.mu.Lock()
		ann := a.announcer
		a.announcer = nil
		wasListening := a.lastMode != "" && a.lastMode != visibilityOff
		a.mu.Unlock()
		if ann != nil {
			ann.Stop()
		}
		a.reconcile(ctx, nil, false)
		if wasListening {
			d.nudgeTailnetDeparture()
		}
	}()

	tick := time.NewTicker(listenRecheck)
	defer tick.Stop()
	tailnetTick := time.NewTicker(tailnetCheckInterval)
	defer tailnetTick.Stop()
	for {
		a.follow(ctx, d)
		select {
		case <-ctx.Done():
			return
		case <-wakeCh:
		case <-tailnetTick.C:
			if d.isHomeWindowOpen() {
				d.refreshTailnetNow(false)
			}
		case <-tick.C:
		}
	}
}

func lanAnnounceInterfaces(networks []localNetwork) []discovery.AnnounceInterface {
	out := make([]discovery.AnnounceInterface, 0, len(networks))
	for _, n := range networks {
		if n.Kind != "lan" {
			continue
		}
		addr, err := netip.ParseAddr(n.Address)
		if err != nil {
			continue
		}
		prefix := n.Prefix
		if !prefix.IsValid() {
			prefix = netip.PrefixFrom(addr, 32)
		}
		idx := n.Index
		if idx <= 0 {
			if nic, err := net.InterfaceByName(n.Interface); err == nil {
				idx = nic.Index
			}
		}
		out = append(out, discovery.AnnounceInterface{
			Name:   n.Interface,
			Index:  idx,
			Addr:   addr,
			Prefix: prefix,
		})
	}
	return out
}

// follow opens and closes listeners and updates the fast announcer as networks
// or visibility change.
func (a *autoListener) follow(ctx context.Context, d *daemon) {
	a.followMu.Lock()
	defer a.followMu.Unlock()
	d.mu.Lock()
	mode := d.visibilityLocked()
	label := d.selfLabelLocked()
	d.mu.Unlock()

	networks, netErr := localNetworks()
	a.mu.Lock()
	ann := a.announcer
	running := a.wakeCh != nil
	prevMode := a.lastMode
	prevNets := a.lastNetworks
	a.mu.Unlock()
	if looking := d.isHomeWindowOpen(); mode == visibilityOff && !looking {
		if ann != nil {
			a.mu.Lock()
			a.announcer = nil
			a.mu.Unlock()
			ann.Stop() // says goodbye
			ann = nil
		}
	} else if ann == nil && running {
		if ann = a.ensureAnnouncer(ctx, d); looking {
			ann.NoteWindowOpen()
		}
	}

	// Send goodbye before closing listeners when leaving "everyone".
	if ann != nil && mode != visibilityEveryone {
		ann.SetState(discovery.AnnounceState{Advertise: false})
	}

	var changed bool
	if mode == visibilityOff {
		changed = a.reconcile(ctx, nil, false)
	} else if netErr == nil {
		changed = a.reconcile(ctx, networks, mode == visibilityEveryone)
	}

	netsChanged := netErr == nil && !slices.Equal(prevNets, networks)
	modeChanged := prevMode != "" && prevMode != mode

	if ann != nil && netErr == nil {
		ann.SetInterfaces(lanAnnounceInterfaces(networks))
		var port uint16
		if mode == visibilityEveryone {
			a.mu.Lock()
			for _, n := range networks {
				if n.Kind == "lan" {
					if l := a.open[n.Address]; l != nil {
						if ap, err := netip.ParseAddrPort(l.address); err == nil {
							port = ap.Port()
							break
						}
					}
				}
			}
			a.mu.Unlock()
		}
		ann.SetState(discovery.AnnounceState{
			Advertise: mode == visibilityEveryone && port > 0,
			Name:      label,
			Device:    ownDevice(),
			Port:      port,
		})
	}

	a.mu.Lock()
	if netErr == nil {
		a.lastNetworks = slices.Clone(networks)
	}
	a.lastMode = mode
	a.mu.Unlock()

	if changed || modeChanged {
		d.wakeHome()
	}
	if modeChanged && mode == visibilityOff && running {
		d.nudgeTailnetDeparture()
	}
	if netsChanged {
		d.onNetworksChanged(mode)
	} else if modeChanged && mode == visibilityEveryone && running {
		d.refreshTailnetNow(true)
	}
}

func (a *autoListener) setLabel(ctx context.Context, label string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	if a.label == label {
		a.mu.Unlock()
		return
	}
	a.label = label
	advertiseDNS := a.lastMode == visibilityEveryone
	var port uint16
	for _, l := range a.open {
		if l.network.Kind == "lan" {
			if port == 0 {
				if ap, err := netip.ParseAddrPort(l.address); err == nil {
					port = ap.Port()
				}
			}
			if advertiseDNS && l.discovery != nil {
				l.discovery.Stop()
				l.discovery, _ = discovery.StartScopedDiscovery(ctx, a.label, l.address, l.network.Interface)
			}
		}
	}
	ann := a.announcer
	a.mu.Unlock()
	if ann != nil && advertiseDNS && port > 0 {
		ann.SetState(discovery.AnnounceState{
			Advertise: true,
			Name:      label,
			Device:    ownDevice(),
			Port:      port,
		})
	}
}

func (a *autoListener) reconcile(ctx context.Context, want []localNetwork, advertiseDNS bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	changed := false
	for ip, l := range a.open {
		if !slices.ContainsFunc(want, func(n localNetwork) bool { return n == l.network }) {
			l.discovery.Stop()
			_ = l.server.Close()
			delete(a.open, ip)
			changed = true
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
			serveLn := ln
			if a.onTailnetConn != nil {
				serveLn = tailnetNotifyListener{Listener: ln, onConn: a.onTailnetConn}
			}
			go l.server.ServeTLS(serveLn, "", "")
			changed = true
		}
		if !advertiseDNS {
			if l.discovery != nil {
				l.discovery.Stop()
				l.discovery = nil
			}
			continue
		}
		if n.Kind == "lan" && (l.discovery == nil || !l.discovery.Status().Advertising) {
			l.discovery.Stop()
			// Not available on every platform. Pairing by code still works.
			l.discovery, _ = discovery.StartScopedDiscovery(ctx, a.label, l.address, n.Interface)
		}
	}
	return changed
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
		d.applyVisibility(d.visibility())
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
	oldVis := d.data.Config.Visibility
	nextVis := visibilityOff
	if next.On {
		if normalizeVisibility(d.data.Config) == visibilityMine {
			nextVis = visibilityMine
		} else {
			nextVis = visibilityEveryone
		}
	}
	d.data.Config.Listening = next
	d.data.Config.Visibility = nextVis
	if err := d.save(); err != nil {
		d.data.Config.Listening = old
		d.data.Config.Visibility = oldVis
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
