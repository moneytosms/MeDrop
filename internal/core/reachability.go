package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"deviceshare/internal/routepolicy"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	syncatomic "sync/atomic"
	"time"
)

const peerReachabilityPath = "/peer/v1/reachability"
const localReachabilityPath = "/v1/networks/reachability"
const reachabilityMarker = "X-Device-Share-Reachability"
const reachabilityCacheLimit = 128
const reachabilityStale = 30 * time.Second
const reachabilityRetention = 10 * time.Minute

var probeMeshRange = netip.MustParsePrefix("100.64.0.0/10")

type probeTimeouts struct {
	dial, tls, header, total time.Duration
}

func probeTimeoutsFor(endpoint string) probeTimeouts {
	if ep, err := netip.ParseAddrPort(endpoint); err == nil && probeMeshRange.Contains(ep.Addr().Unmap()) {
		return probeTimeouts{
			dial:   3 * time.Second,
			tls:    3 * time.Second,
			header: 3 * time.Second,
			total:  5 * time.Second,
		}
	}
	return probeTimeouts{
		dial:   800 * time.Millisecond,
		tls:    time.Second,
		header: time.Second,
		total:  1300 * time.Millisecond,
	}
}

var probePinMismatch = errors.New("reachability certificate mismatch")
var probeCertificateInvalid = errors.New("reachability certificate invalid")

type routeObservation struct {
	Endpoint   string    `json:"endpoint"`
	Status     string    `json:"status"`
	ObservedAt time.Time `json:"observed_at"`
	LatencyMS  *int64    `json:"latency_ms,omitempty"`
}

type peerObservation struct {
	Peer        string             `json:"peer"`
	Fingerprint string             `json:"fingerprint"`
	ObservedAt  time.Time          `json:"observed_at"`
	LastSeen    *time.Time         `json:"last_seen,omitempty"`
	Status      string             `json:"status"`
	Stale       bool               `json:"stale"`
	Routes      []routeObservation `json:"routes"`
}

type reachabilityCacheEntry struct {
	observation peerObservation
	peer        Peer
}

type reachabilityRequest struct{ name, pin string }

func parseReachabilityRequest(body io.Reader) (reachabilityRequest, bool) {
	var q reachabilityRequest
	dec := json.NewDecoder(body)
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return q, false
	}
	var havePeer, havePin bool
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return q, false
		}
		switch token {
		case "peer":
			if havePeer || dec.Decode(&q.name) != nil {
				return q, false
			}
			havePeer = true
		case "target_fingerprint":
			if havePin || dec.Decode(&q.pin) != nil {
				return q, false
			}
			havePin = true
		default:
			return q, false
		}
	}
	token, err := dec.Token()
	return q, err == nil && token == json.Delim('}') && dec.Decode(new(any)) == io.EOF &&
		havePeer && havePin && validConfigPeerName(q.name) == nil && validReceivingFingerprint(q.pin)
}

func sameReachabilityPeer(a, b Peer) bool {
	return a.Name == b.Name && a.Fingerprint == b.Fingerprint && a.Address == b.Address && slices.Equal(a.Endpoints, b.Endpoints)
}

// Diagnostics never make an ordinary hostname or public IP newly reachable.
// Restrict this optional probe to exact already-configured numeric private,
// loopback, CGNAT or scoped IPv6 link-local endpoints. Do not resolve DNS.
func permittedProbeEndpoint(endpoint string) bool {
	ep, err := netip.ParseAddrPort(endpoint)
	if err != nil || ep.Port() == 0 {
		return false
	}
	addr := ep.Addr()
	if addr.Is6() && addr.IsLinkLocalUnicast() {
		if addr.Zone() == "" {
			return false
		}
		nic, err := net.InterfaceByName(addr.Zone())
		return err == nil && nic.Flags&net.FlagUp != 0 && nic.Flags&net.FlagLoopback == 0
	}
	if addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || probeMeshRange.Contains(addr)
}

// This is a deliberately tiny peer operation: it has no body or remote path;
// the TLS server has authenticated the caller, and trust is rechecked here.
func (d *daemon) receiveReachability(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodHead || r.URL.ForceQuery || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
		return
	}
	if _, ok := d.peerByFingerprint(fingerprint(r.TLS.PeerCertificates[0].Raw)); !ok {
		http.Error(w, "revoked", http.StatusForbidden)
		return
	}
	w.Header().Set(reachabilityMarker, "v1")
	w.WriteHeader(http.StatusNoContent)
}

type probeDialer func(context.Context, string, string) (net.Conn, error)

func probeReachabilityEndpoint(ctx context.Context, endpoint, pin string, cert tls.Certificate, dial probeDialer) routeObservation {
	result := routeObservation{Endpoint: endpoint, Status: "not_probed", ObservedAt: time.Now().UTC()}
	if !permittedProbeEndpoint(endpoint) {
		return result
	}
	timeouts := probeTimeoutsFor(endpoint)
	if dial == nil {
		dial = (&net.Dialer{Timeout: timeouts.dial}).DialContext
	}
	start := time.Now()
	var connected, verified syncatomic.Bool
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if validCert(raw) != nil {
				return probeCertificateInvalid
			}
			if fingerprint(raw[0]) != pin {
				return probePinMismatch
			}
			verified.Store(true)
			return nil
		}}
	tr := &http.Transport{TLSClientConfig: cfg, TLSHandshakeTimeout: timeouts.tls, ResponseHeaderTimeout: timeouts.header,
		DisableKeepAlives: true, MaxResponseHeaderBytes: 4 << 10,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			// Only the exact numeric endpoint from the paired record can be
			// dialed. Redirects and proxy discovery are disabled.
			conn, err := dial(ctx, "tcp", endpoint)
			if err == nil {
				connected.Store(true)
			}
			return conn, err
		}}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: timeouts.total, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r, err := http.NewRequestWithContext(ctx, http.MethodHead, peerURL(endpoint, peerReachabilityPath), nil)
	if err != nil {
		return result
	}
	res, err := c.Do(r)
	result.ObservedAt = time.Now().UTC()
	if err != nil {
		switch {
		case errors.Is(err, routepolicy.ErrBlocked):
			result.Status = "not_probed"
		case errors.Is(err, probePinMismatch):
			result.Status = "auth_mismatch"
		case errors.Is(err, probeCertificateInvalid):
			result.Status = "auth_rejected"
		case ctx.Err() != nil:
			result.Status = "unknown"
		case !connected.Load():
			result.Status = "offline"
		default:
			result.Status = "unknown" // TCP/TLS failure alone cannot prove a revoked pin or offline device.
		}
		return result
	}
	res.Body.Close()
	switch {
	case !verified.Load():
		result.Status = "unknown"
	case res.StatusCode == http.StatusNoContent && res.Header.Get(reachabilityMarker) == "v1":
		result.Status = "reachable"
		ms := time.Since(start).Milliseconds()
		result.LatencyMS = &ms
	case res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusUnauthorized:
		result.Status = "auth_rejected"
	default:
		result.Status = "probe_unavailable" // Older authenticated peer or incompatible API.
	}
	return result
}

func summarizeReachability(routes []routeObservation) (string, *time.Time) {
	var last *time.Time
	mismatch, rejected, unavailable, allOffline := false, false, false, len(routes) > 0
	for _, r := range routes {
		switch r.Status {
		case "reachable":
			if last == nil || r.ObservedAt.After(*last) {
				t := r.ObservedAt
				last = &t
			}
		case "auth_mismatch":
			mismatch = true
		case "auth_rejected":
			rejected = true
		case "probe_unavailable":
			unavailable = true
		}
		allOffline = allOffline && r.Status == "offline"
	}
	switch {
	case last != nil:
		return "reachable", last
	case mismatch:
		return "auth_mismatch", nil
	case rejected:
		return "auth_rejected", nil
	case unavailable:
		return "probe_unavailable", nil
	case allOffline:
		return "offline", nil
	}
	return "unknown", nil
}

// Caller holds d.mu. Trust changes expire previously seen state and prevent
// a probe started before a revoke/re-pair from committing after it.
func (d *daemon) invalidateReachabilityLocked(name string) {
	d.reachabilityGeneration++
	delete(d.reachability, name)
}

func (d *daemon) reachabilitySnapshotLocked(now time.Time) []peerObservation {
	rows := []peerObservation{}
	for name, entry := range d.reachability {
		p, ok := d.data.Peers[name]
		v := entry.observation
		age := now.Sub(v.ObservedAt)
		if !ok || !sameReachabilityPeer(entry.peer, p) || age < 0 || age > reachabilityRetention {
			delete(d.reachability, name)
			continue
		}
		v.Routes = append([]routeObservation{}, v.Routes...)
		if v.LastSeen != nil {
			if seenAge := now.Sub(*v.LastSeen); seenAge < 0 || seenAge > reachabilityRetention {
				v.LastSeen = nil
			}
		}
		if age > reachabilityStale {
			v.Stale = true
			v.Status = "unknown"
		}
		rows = append(rows, v)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Peer < rows[j].Peer })
	return rows
}

func (d *daemon) controlReachability(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid reachability request", 400)
		return
	}
	if r.Method == http.MethodGet {
		d.mu.Lock()
		defer d.mu.Unlock()
		emit(w, d.reachabilitySnapshotLocked(time.Now()))
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
	q, ok := parseReachabilityRequest(http.MaxBytesReader(w, r.Body, 1024))
	if !ok || r.Context().Err() != nil {
		http.Error(w, "invalid reachability request", 400)
		return
	}
	if !d.reachabilityMu.TryLock() {
		http.Error(w, "another reachability probe is active", 429)
		return
	}
	defer d.reachabilityMu.Unlock()
	d.mu.Lock()
	p, ok := d.data.Peers[q.name]
	p.Endpoints = slices.Clone(p.Endpoints)
	generation := d.reachabilityGeneration
	d.mu.Unlock()
	if !ok || p.Fingerprint != q.pin || len(p.Endpoints) > 7 {
		http.Error(w, "paired device changed; review again", 409)
		return
	}
	currentLocked := func() bool {
		now, exists := d.data.Peers[q.name]
		return exists && d.reachabilityGeneration == generation && sameReachabilityPeer(p, now)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 11*time.Second)
	defer cancel()
	v := peerObservation{Peer: q.name, Fingerprint: q.pin, Routes: []routeObservation{}}
	seen := map[string]bool{}
	for _, endpoint := range append([]string{p.Address}, p.Endpoints...) {
		if seen[endpoint] {
			continue
		}
		seen[endpoint] = true
		d.mu.Lock()
		current := currentLocked()
		d.mu.Unlock()
		if !current || ctx.Err() != nil {
			http.Error(w, "probe no longer current; review the paired device", 409)
			return
		}
		v.Routes = append(v.Routes, probeReachabilityEndpoint(ctx, endpoint, q.pin, d.cert, d.routePolicy.Dialer(probeTimeoutsFor(endpoint).dial)))
	}
	v.ObservedAt = time.Now().UTC()
	v.Status, v.LastSeen = summarizeReachability(v.Routes)
	d.mu.Lock()
	defer d.mu.Unlock()
	if !currentLocked() || ctx.Err() != nil {
		http.Error(w, "probe no longer current; review the paired device", 409)
		return
	}
	_ = d.reachabilitySnapshotLocked(v.ObservedAt)
	if old, exists := d.reachability[q.name]; exists && v.LastSeen == nil && sameReachabilityPeer(old.peer, p) && old.observation.LastSeen != nil {
		if age := v.ObservedAt.Sub(*old.observation.LastSeen); age >= 0 && age <= reachabilityRetention {
			v.LastSeen = old.observation.LastSeen
		}
	}
	if d.reachability == nil {
		d.reachability = map[string]reachabilityCacheEntry{}
	}
	if _, exists := d.reachability[q.name]; !exists && len(d.reachability) >= reachabilityCacheLimit {
		var oldest string
		for name, entry := range d.reachability {
			if oldest == "" || entry.observation.ObservedAt.Before(d.reachability[oldest].observation.ObservedAt) {
				oldest = name
			}
		}
		delete(d.reachability, oldest)
	}
	d.reachability[q.name] = reachabilityCacheEntry{peer: p, observation: v}
	emit(w, v)
}
