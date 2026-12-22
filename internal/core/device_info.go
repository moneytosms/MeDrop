package core

import (
	"context"
	"deviceshare/internal/peerinfo"
	"io"
	"net"
	"net/http"
	"slices"
	"time"
)

const peerDeviceInfoPath = "/peer/v1/device-info"
const localDeviceInfoPath = "/v1/networks/device-info"

// No query/body/path payload. Normal peer TLS has authenticated the caller;
// recheck its still-paired fingerprint before returning a tiny enum-only
// advertisement. The real hardware type is intentionally not guessed.
func (d *daemon) receiveDeviceInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet || r.URL.ForceQuery || r.URL.RawQuery != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
		return
	}
	if _, ok := d.peerByFingerprint(fingerprint(r.TLS.PeerCertificates[0].Raw)); !ok {
		http.Error(w, "revoked", 403)
		return
	}
	emit(w, peerinfo.Local())
}

func (d *daemon) deviceInfoEndpoint(ctx context.Context, endpoint, pin string) (peerinfo.Advertisement, bool) {
	if !permittedProbeEndpoint(endpoint) {
		return peerinfo.Advertisement{}, false
	}
	// Use the normal exact-pin TLS client, with the same immutable outbound
	// policy and exact configured numeric endpoint. No DNS, redirects, proxy,
	// compression or large response headers/body for this diagnostic.
	c, tr := d.clipboardPeerClient(pin)
	defer tr.CloseIdleConnections()
	dial := d.routePolicy.Dialer(800 * time.Millisecond)
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx, "tcp", endpoint) }
	tr.MaxResponseHeaderBytes = 4 << 10
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = time.Second
	tr.TLSHandshakeTimeout = time.Second
	c.Timeout = 1500 * time.Millisecond
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL(endpoint, peerDeviceInfoPath), nil)
	if err != nil {
		return peerinfo.Advertisement{}, false
	}
	res, err := c.Do(req)
	if err != nil {
		return peerinfo.Advertisement{}, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > peerinfo.MaxAdvertisementBytes || res.Header.Get("Content-Encoding") != "" {
		return peerinfo.Advertisement{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, peerinfo.MaxAdvertisementBytes+1))
	if err != nil {
		return peerinfo.Advertisement{}, false
	}
	meta, err := peerinfo.Decode(raw)
	return meta, err == nil
}

// Only explicit authenticated local POST may trigger a probe. Share the
// diagnostic mutex and trust-generation check with reachability; do not
// modify its cache, stored peer records or any other persisted state.
func (d *daemon) controlDeviceInfo(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid device info request", 400)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
	q, ok := parseReachabilityRequest(http.MaxBytesReader(w, r.Body, 1024))
	if !ok || r.Context().Err() != nil {
		http.Error(w, "invalid device info request", 400)
		return
	}
	if !d.reachabilityMu.TryLock() {
		http.Error(w, "another diagnostic probe is active", 429)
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
		meta, ok := d.deviceInfoEndpoint(ctx, endpoint, q.pin)
		d.mu.Lock()
		current = currentLocked()
		if !current || ctx.Err() != nil {
			d.mu.Unlock()
			http.Error(w, "probe no longer current; review the paired device", 409)
			return
		}
		if ok {
			emit(w, peerinfo.Observation{Peer: q.name, Fingerprint: q.pin, ObservedAt: time.Now().UTC(), SelfReported: true, Info: meta})
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
	}
	http.Error(w, "device info unavailable from permitted endpoints", http.StatusBadGateway)
}
