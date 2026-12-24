package core

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"slices"
	"sort"
	"time"

	"deviceshare/internal/discovery"
)

const localTailscaleGrantsPath = "/v1/discovery/tailscale-grants"
const localTailscaleFromPeerPath = "/v1/discovery/tailscale-from-peer"
const peerTailscaleHintsPath = "/peer/v1/discovery/tailscale"

// Session-only grant; trust changes remove it. The serial token protects
// against revoke/regrant while an inventory lookup is in flight.
type tailscaleShareGrant struct {
	pin, token string
	last       time.Time
}
type tailscaleShareRow struct {
	Peer        string `json:"peer"`
	Fingerprint string `json:"fingerprint"`
	Enabled     bool   `json:"enabled"`
}

func (d *daemon) controlTailscaleGrants(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	switch r.Method {
	case http.MethodGet:
		d.mu.Lock()
		defer d.mu.Unlock()
		if len(d.data.Peers) > 1024 {
			http.Error(w, "too many peers", 507)
			return
		}
		rows := make([]tailscaleShareRow, 0, len(d.data.Peers))
		for _, p := range d.data.Peers {
			rows = append(rows, tailscaleShareRow{p.Name, p.Fingerprint, d.tailscaleShareGrants[p.Name].pin == p.Fingerprint})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].Peer < rows[j].Peer })
		emit(w, struct {
			Peers []tailscaleShareRow `json:"peers"`
		}{rows})
	case http.MethodPost:
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
		var q struct {
			Peer        string `json:"peer"`
			Fingerprint string `json:"fingerprint"`
			Enabled     *bool  `json:"enabled"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || q.Enabled == nil || validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Fingerprint) {
			http.Error(w, "invalid grant", 400)
			return
		}
		d.mu.Lock()
		warm := false
		defer func() {
			if warm {
				d.tailscaleInventory.read(r.Context(), time.Now, discovery.TailscaleDevices)
			}
		}()
		defer d.mu.Unlock()
		p, ok := d.data.Peers[q.Peer]
		if !ok || p.Fingerprint != q.Fingerprint {
			http.Error(w, "paired device changed", 409)
			return
		}
		if *q.Enabled {
			if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
				http.Error(w, "local Tailscale inventory unavailable on this platform", 501)
				return
			}
			if d.tailscaleShareGrants[q.Peer].pin != p.Fingerprint {
				if len(d.tailscaleShareGrants) >= 128 {
					http.Error(w, "too many grants", 507)
					return
				}
				if d.tailscaleShareGrants == nil {
					d.tailscaleShareGrants = map[string]tailscaleShareGrant{}
				}
				d.tailscaleShareGrants[q.Peer] = tailscaleShareGrant{pin: p.Fingerprint, token: random()}
				warm = true
			}
		} else {
			delete(d.tailscaleShareGrants, q.Peer)
		}
		emit(w, tailscaleShareRow{q.Peer, q.Fingerprint, *q.Enabled})
	default:
		http.Error(w, "method not allowed", 405)
	}
}

func (d *daemon) receiveTailscaleHints(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || r.URL.ForceQuery || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	var name string
	var grant tailscaleShareGrant
	for alias, p := range d.data.Peers {
		if p.Fingerprint == pin && d.tailscaleShareGrants[alias].pin == pin {
			name = alias
			grant = d.tailscaleShareGrants[alias]
			break
		}
	}
	if name == "" {
		d.mu.Unlock()
		http.Error(w, "not granted", 403)
		return
	}
	if time.Since(grant.last) < 5*time.Second {
		d.mu.Unlock()
		http.Error(w, "refresh too soon", 429)
		return
	}
	grant.last = time.Now()
	d.tailscaleShareGrants[name] = grant
	d.mu.Unlock()
	v := d.tailscaleInventory.sharedSnapshot(time.Now())
	if !v.Available {
		http.Error(w, "inventory unavailable", 503)
		return
	}
	rows := make([]discovery.TailscaleCandidate, 0, len(v.Candidates))
	// Exclude the source IP of the requesting peer, including an alternate
	// address in the same row, without using remote claims about identity.
	remote, _ := netip.ParseAddrPort(r.RemoteAddr)
	for _, row := range v.Candidates {
		skip := false
		for _, addr := range append([]string{row.Address}, row.AlternateAddresses...) {
			ep, _ := netip.ParseAddrPort(addr)
			if remote.IsValid() && ep.Addr().Unmap() == remote.Addr().Unmap() {
				skip = true
				break
			}
		}
		if !skip {
			rows = append(rows, row)
		}
	}
	if len(rows) > discovery.SharedTailscaleMaxCandidates {
		rows = rows[:discovery.SharedTailscaleMaxCandidates]
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.data.Peers[name]
	if !ok || p.Fingerprint != pin || d.tailscaleShareGrants[name].token != grant.token || r.Context().Err() != nil {
		http.Error(w, "grant changed", 403)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Second))
	emit(w, discovery.SharedTailscaleHints{Candidates: rows})
}

func (d *daemon) tailscaleHintsEndpoint(ctx context.Context, endpoint, pin string) (discovery.SharedTailscaleHints, bool) {
	if !permittedProbeEndpoint(endpoint) {
		return discovery.SharedTailscaleHints{}, false
	}
	c, tr := d.clipboardPeerClient(pin)
	defer tr.CloseIdleConnections()
	dial := d.routePolicy.Dialer(800 * time.Millisecond)
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "tcp", endpoint) }
	tr.MaxResponseHeaderBytes = 4 << 10
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = 4 * time.Second
	tr.TLSHandshakeTimeout = time.Second
	c.Timeout = 5 * time.Second
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL(endpoint, peerTailscaleHintsPath), nil)
	if err != nil {
		return discovery.SharedTailscaleHints{}, false
	}
	res, err := c.Do(req)
	if err != nil {
		return discovery.SharedTailscaleHints{}, false
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || res.ContentLength > discovery.SharedTailscaleMaxBytes || res.Header.Get("Content-Encoding") != "" {
		return discovery.SharedTailscaleHints{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, discovery.SharedTailscaleMaxBytes+1))
	if err != nil {
		return discovery.SharedTailscaleHints{}, false
	}
	v, err := discovery.DecodeSharedTailscaleHints(raw)
	return v, err == nil
}

func (d *daemon) controlTailscaleFromPeer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
	q, ok := parseReachabilityRequest(http.MaxBytesReader(w, r.Body, 1024))
	if !ok {
		http.Error(w, "invalid peer selection", 400)
		return
	}
	if !d.reachabilityMu.TryLock() {
		http.Error(w, "another diagnostic active", 429)
		return
	}
	defer d.reachabilityMu.Unlock()
	d.mu.Lock()
	p, ok := d.data.Peers[q.name]
	p.Endpoints = slices.Clone(p.Endpoints)
	generation := d.reachabilityGeneration
	d.mu.Unlock()
	if !ok || p.Fingerprint != q.pin || len(p.Endpoints) > 7 {
		http.Error(w, "paired device changed", 409)
		return
	}
	currentLocked := func() bool {
		p2, exists := d.data.Peers[q.name]
		return exists && d.reachabilityGeneration == generation && sameReachabilityPeer(p, p2)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	seen := map[string]bool{}
	for _, ep := range append([]string{p.Address}, p.Endpoints...) {
		if seen[ep] {
			continue
		}
		seen[ep] = true
		d.mu.Lock()
		current := currentLocked()
		d.mu.Unlock()
		if !current || ctx.Err() != nil {
			break
		}
		v, success := d.tailscaleHintsEndpoint(ctx, ep, q.pin)
		d.mu.Lock()
		current = currentLocked()
		if current && success && ctx.Err() == nil {
			emit(w, discovery.TailscaleInventory{Available: true, Candidates: v.Candidates, Message: "Suggestions from paired device. Pair explicitly before sending."})
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
		if !current {
			break
		}
	}
	http.Error(w, "Tailscale suggestions unavailable: source may be offline, unsupported, or not sharing suggestions", 502)
}

// Only local grant creation and the local timer may invoke provider tooling.
// A remote request can read a nonexpired snapshot, never start a subprocess.
func (c *tailscaleInventoryCache) sharedSnapshot(now time.Time) discovery.TailscaleInventory {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refreshed.IsZero() || now.Sub(c.refreshed) >= inventoryRefreshInterval+5*time.Second {
		return discovery.TailscaleInventory{}
	}
	return c.result
}
func (d *daemon) refreshSharedTailscale(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			d.mu.Lock()
			enabled := len(d.tailscaleShareGrants) > 0
			d.mu.Unlock()
			if enabled {
				d.tailscaleInventory.read(ctx, time.Now, discovery.TailscaleDevices)
			}
		}
	}
}
