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
	scanSlots    = 50
	scanTimeout  = 500 * time.Millisecond
	scanInterval = time.Minute
	scanNetworks = 3
)

func nearbyScanInterval(announced bool) time.Duration {
	if announced {
		return 5 * scanInterval
	}
	return scanInterval
}

type nearbyAbout struct{ name, device string }

// scanNearby runs after a refresh, so current announcements are known first.
func (d *daemon) scanNearby(ctx context.Context) {
	if d.auto == nil || !d.listeningView().On {
		return
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Second):
	}
	d.scanNearbyNow(ctx, d.discoveryStatus().Candidates)
}

func (d *daemon) scanNearbyNow(ctx context.Context, announced []discovery.Candidate) {
	l := &d.live
	networks, err := localNetworks()
	if err != nil {
		return
	}
	hosts, key := scanHosts(networks)
	l.mu.Lock()
	due := key != l.scanKey || time.Since(l.scanAt) >= nearbyScanInterval(len(announced) > 0)
	if due {
		l.scanKey, l.scanAt = key, time.Now()
	}
	l.mu.Unlock()
	if due {
		known := make(map[string]bool, len(announced))
		for _, c := range announced {
			known[c.Address] = true
		}
		addresses := hosts[:0]
		for _, address := range hosts {
			if !known[address] {
				addresses = append(addresses, address)
			}
		}
		d.findAt(ctx, addresses)
	}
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
	d.live.scanned = found
	d.live.mu.Unlock()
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
