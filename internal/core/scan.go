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
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"deviceshare/internal/discovery"
)

// Some Wi-Fi networks drop announcements, so ask nearby addresses even when
// other devices announce themselves.
const (
	scanSlots        = 50
	scanTimeout      = 500 * time.Millisecond
	scanFastInterval = 10 * time.Second
	scanIdleInterval = time.Minute
	scanNetworks     = 3
)

func nearbyScanInterval(foundLastScan bool) time.Duration {
	if foundLastScan {
		return scanIdleInterval
	}
	return scanFastInterval
}

type nearbyAbout struct{ name, device string }

// scanNearby runs when a home window is open (including while receiving is off
// or set to my devices) so networks that drop multicast still discover peers.
func (d *daemon) scanNearby(ctx context.Context) {
	if d.auto == nil {
		return
	}
	d.scanNearbyNow(ctx, false)
}

func (d *daemon) scanNearbyNow(ctx context.Context, _ bool) {
	l := &d.live
	networks, err := localNetworks()
	if err != nil {
		return
	}
	hosts, key := scanHosts(networks)
	l.mu.Lock()
	due := !l.scanBusy && (key != l.scanKey || l.scanAt.IsZero() || time.Since(l.scanAt) >= nearbyScanInterval(l.scanFound))
	if due {
		l.scanBusy = true
		l.scanKey, l.scanAt = key, time.Now()
	}
	l.mu.Unlock()
	if !due {
		return
	}
	defer func() {
		l.mu.Lock()
		l.scanBusy = false
		l.mu.Unlock()
	}()
	hosts = orderScanHosts(hosts, d.knownScanAddresses())
	d.findAt(ctx, hosts)
}

// knownScanAddresses collects addresses worth checking first during a scan:
// paired peers, previously seen scanned/peeked addresses, and announced hints.
func (d *daemon) knownScanAddresses() []string {
	var out []string
	seen := map[string]bool{}
	add := func(ep string) {
		if ep != "" && !seen[ep] {
			seen[ep] = true
			out = append(out, ep)
		}
	}
	d.mu.Lock()
	for _, p := range d.data.Peers {
		add(p.Address)
		for _, ep := range p.Endpoints {
			add(ep)
		}
	}
	d.mu.Unlock()
	d.live.mu.Lock()
	for _, c := range d.live.scanned {
		add(c.Address)
	}
	for addr, v := range d.live.peeked {
		if v.pin != "" {
			add(addr)
		}
	}
	d.live.mu.Unlock()
	for _, c := range d.auto.fastCandidates() {
		add(c.Address)
	}
	for _, c := range d.discoveryStatus().Candidates {
		add(c.Address)
	}
	return out
}

// orderScanHosts moves any known addresses present in hosts to the front while
// keeping the exact same host set and limits.
func orderScanHosts(hosts, known []string) []string {
	if len(hosts) == 0 || len(known) == 0 {
		return hosts
	}
	allowed := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		allowed[h] = true
	}
	out := make([]string, 0, len(hosts))
	added := make(map[string]bool, len(hosts))
	for _, k := range known {
		if allowed[k] && !added[k] {
			added[k] = true
			out = append(out, k)
		}
	}
	for _, h := range hosts {
		if !added[h] {
			added[h] = true
			out = append(out, h)
		}
	}
	return out
}

// scanHosts lists the addresses to ask, and names the networks they are on.
func scanHosts(networks []localNetwork) (hosts []string, key string) {
	lan := slices.DeleteFunc(slices.Clone(networks), func(n localNetwork) bool { return n.Kind != "lan" })
	for _, n := range lan[:min(len(lan), scanNetworks)] {
		own, err := netip.ParseAddr(n.Address)
		if err != nil {
			continue
		}
		key += n.Interface + " " + n.Prefix.String() + "\n"
		for _, ip := range discovery.IPv4ScanHosts(n.Prefix, own) {
			hosts = append(hosts, net.JoinHostPort(ip.String(), strconv.Itoa(discovery.DefaultTailscalePeerPort)))
		}
	}
	return hosts, key
}

// findAt replaces the scanned devices with those that answer now. A device
// that left the network is gone after the next scan.
func (d *daemon) findAt(ctx context.Context, addresses []string) {
	dial := d.routePolicy.Dialer(scanTimeout)
	var mu sync.Mutex
	var found []discovery.Candidate
	next := make(chan string)
	var workers sync.WaitGroup
	for range min(scanSlots, len(addresses)) {
		workers.Go(func() {
			for address := range next {
				conn, err := dial(ctx, "tcp", address)
				if err != nil {
					continue
				}
				conn.Close()
				mu.Lock()
				found = append(found, discovery.Candidate{Address: address})
				mu.Unlock()
			}
		})
	}
	for _, address := range addresses {
		if ctx.Err() != nil {
			break
		}
		next <- address
	}
	close(next)
	workers.Wait()
	if ctx.Err() != nil {
		return
	}
	slices.SortFunc(found, func(a, b discovery.Candidate) int { return strings.Compare(a.Address, b.Address) })
	d.peekNearby(ctx, found)
	d.live.mu.Lock()
	changed := !slices.Equal(d.live.scanned, found)
	d.live.scanned = found
	d.live.scanFound = len(found) > 0
	d.live.mu.Unlock()
	if changed {
		d.wakeHome()
	}
}

// aboutPeer asks a nearby device for the label it would announce. It is a hint
// for display only. The certificate shown is made for this one question, so
// strangers cannot recognize this device by it later.
func (d *daemon) aboutPeer(ctx context.Context, address, pin string) nearbyAbout {
	der, key, err := newCertificate()
	if err != nil {
		return nearbyAbout{}
	}
	tr := &http.Transport{DisableKeepAlives: true, DialContext: d.routePolicy.Dialer(peekTimeout), TLSClientConfig: &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if validCert(raw) != nil || fingerprint(raw[0]) != pin {
				return errors.New("device identity changed")
			}
			return nil
		}}}
	client := &http.Client{Transport: tr, Timeout: 2 * peekTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(address, pairPathPrefix+"about"), nil)
	if err != nil {
		return nearbyAbout{}
	}
	res, err := client.Do(req)
	if err != nil {
		return nearbyAbout{}
	}
	defer res.Body.Close()
	var about struct {
		Name   string `json:"name"`
		Device string `json:"device"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1024)).Decode(&about) != nil || about.Name == "" {
		return nearbyAbout{}
	}
	return nearbyAbout{discovery.DisplayLabel(about.Name), deviceKind(about.Device)}
}
