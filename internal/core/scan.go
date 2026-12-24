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
	"sort"
	"strconv"
	"sync"
	"time"

	"deviceshare/internal/discovery"
)

const scanLimit = 50
const scanTimeout = 500 * time.Millisecond
const scanInterval = time.Minute

var scanAddressSource = func() ([]localNetwork, error) { return localNetworks() }
var scanDial = func(ctx context.Context, network, address string, timeout time.Duration) (net.Conn, error) {
	return (&net.Dialer{Timeout: timeout}).DialContext(ctx, network, address)
}

type nearbyAbout struct {
	name   string
	device string
}

func (d *daemon) scanNearby(ctx context.Context) {
	if d.runCtx != nil && d.runCtx.Err() != nil || !d.listeningView().On {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Second):
	}
	if len(d.discoveryStatus().Candidates) > 0 {
		return
	}
	d.live.mu.Lock()
	reachable := false
	for _, v := range d.live.presence {
		reachable = reachable || v.ready
	}
	d.live.mu.Unlock()
	if reachable {
		return
	}
	networks, err := scanAddressSource()
	if err != nil || ctx.Err() != nil || !d.listeningView().On {
		return
	}
	var selected []localNetwork
	d.live.mu.Lock()
	if d.live.scanAt == nil {
		d.live.scanAt = map[string]time.Time{}
	}
	selected = scanNetworksDue(networks, d.live.scanAt, time.Now())
	for _, n := range selected {
		d.live.scanAt[scanNetworkKey(n)] = time.Now()
	}
	known := map[string]bool{}
	for _, c := range d.live.scanned {
		known[c.Address] = true
	}
	for address := range d.live.peeked {
		known[address] = true
	}
	d.live.mu.Unlock()
	for _, c := range d.discoveryStatus().Candidates {
		knownHost, _, err := net.SplitHostPort(c.Address)
		if err == nil {
			knownHost = net.JoinHostPort(knownHost, strconv.Itoa(discovery.DefaultTailscalePeerPort))
			known[knownHost] = true
		}
	}
	d.live.mu.Lock()
	mesh := append([]discovery.TailscaleCandidate(nil), d.live.mesh...)
	d.live.mu.Unlock()
	for _, c := range mesh {
		if host, _, err := net.SplitHostPort(c.Address); err == nil {
			known[net.JoinHostPort(host, strconv.Itoa(discovery.DefaultTailscalePeerPort))] = true
		}
	}
	d.mu.Lock()
	peers := make([]Peer, 0, len(d.data.Peers))
	for _, p := range d.data.Peers {
		peers = append(peers, p)
	}
	d.mu.Unlock()
	for _, p := range peers {
		for _, address := range d.peerRoutes(p) {
			host, _, err := net.SplitHostPort(address)
			if err == nil {
				known[net.JoinHostPort(host, strconv.Itoa(discovery.DefaultTailscalePeerPort))] = true
			}
		}
	}
	if len(selected) == 0 {
		return
	}
	scanCtx, cancel := context.WithCancel(ctx)
	watchDone := make(chan struct{})
	go func() {
		tick := time.NewTicker(100 * time.Millisecond)
		defer tick.Stop()
		defer close(watchDone)
		for {
			select {
			case <-scanCtx.Done():
				return
			case <-tick.C:
				if !d.listeningView().On {
					cancel()
					return
				}
			}
		}
	}()
	for _, c := range scanSubnetKnown(scanCtx, selected, known, scanDial) {
		if scanCtx.Err() != nil || !d.listeningView().On || known[c.Address] {
			break
		}
		pin := d.peekPinTimeout(scanCtx, c.Address, scanTimeout)
		if pin == "" {
			continue
		}
		name, device, ok := d.aboutPeer(scanCtx, c.Address, pin)
		if !ok {
			continue
		}
		c.Name = name
		d.live.mu.Lock()
		if d.live.peeked == nil {
			d.live.peeked = map[string]peekedPin{}
		}
		if d.live.about == nil {
			d.live.about = map[string]nearbyAbout{}
		}
		d.live.peeked[c.Address] = peekedPin{pin: pin, at: time.Now()}
		d.live.about[c.Address] = nearbyAbout{name: name, device: device}
		d.live.scanned = append(d.live.scanned, c)
		d.live.mu.Unlock()
	}
	cancel()
	<-watchDone
}

func scanNetworkKey(n localNetwork) string { return n.Interface + "\x00" + n.Prefix.String() }

func fallbackScanNeeded(announced, reachable bool) bool { return !announced && !reachable }

func scanNetworksDue(networks []localNetwork, last map[string]time.Time, now time.Time) []localNetwork {
	selected := make([]localNetwork, 0, 3)
	for _, n := range networks {
		if n.Kind != "lan" || !n.Prefix.IsValid() || now.Sub(last[scanNetworkKey(n)]) < scanInterval {
			continue
		}
		selected = append(selected, n)
		if len(selected) == 3 {
			break
		}
	}
	return selected
}

// scanSubnet probes only filtered LAN prefixes supplied by listening.go.
func scanSubnet(ctx context.Context, networks []localNetwork, dial func(context.Context, string, string, time.Duration) (net.Conn, error)) []discovery.Candidate {
	return scanSubnetKnown(ctx, networks, nil, dial)
}

func scanSubnetKnown(ctx context.Context, networks []localNetwork, known map[string]bool, dial func(context.Context, string, string, time.Duration) (net.Conn, error)) []discovery.Candidate {
	seen := map[string]bool{}
	type target struct{ address string }
	targets := make(chan target, scanLimit)
	results := make(chan discovery.Candidate, 3*254)
	var workers sync.WaitGroup
	for range scanLimit {
		workers.Go(func() {
			for target := range targets {
				lim, cancel := context.WithTimeout(ctx, scanTimeout)
				conn, err := dial(lim, "tcp", target.address, scanTimeout)
				cancel()
				if err == nil {
					_ = conn.Close()
					results <- discovery.Candidate{Address: target.address}
				}
			}
		})
	}
	count := 0
	for _, n := range networks {
		if n.Kind != "lan" || count >= 3 || !n.Prefix.IsValid() {
			continue
		}
		own, err := netip.ParseAddr(n.Address)
		if err != nil {
			continue
		}
		count++
		for _, ip := range discovery.IPv4ScanHosts(n.Prefix, own) {
			if ctx.Err() != nil {
				break
			}
			address := net.JoinHostPort(ip.String(), strconv.Itoa(discovery.DefaultTailscalePeerPort))
			if !seen[address] && !known[address] {
				seen[address] = true
				targets <- target{address}
			}
		}
	}
	close(targets)
	workers.Wait()
	close(results)
	out := make([]discovery.Candidate, 0, len(results))
	for c := range results {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

func (d *daemon) aboutPeer(ctx context.Context, address, pin string) (string, string, bool) {
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if validCert(raw) != nil || fingerprint(raw[0]) != pin {
				return errors.New("device identity changed")
			}
			return nil
		}}, DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
		return d.routePolicy.Dialer(scanTimeout)(ctx, network, addr)
	}, DisableKeepAlives: true}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: scanTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(address, pairPathPrefix+"about"), http.NoBody)
	if err != nil {
		return "", "", false
	}
	res, err := client.Do(req)
	if err != nil {
		return "", "", false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", "", false
	}
	var about struct {
		Name   string `json:"name"`
		Device string `json:"device"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, res.Body, 256)).Decode(&about); err != nil || about.Name == "" {
		return "", "", false
	}
	return discovery.DisplayLabel(about.Name), deviceKind(about.Device), true
}
