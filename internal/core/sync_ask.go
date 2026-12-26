package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"runtime"
	"sync"
	"time"
)

const (
	peerSyncAskPath     = "/peer/v1/sync/ask"
	localSyncAskPath    = "/v1/sync/ask"
	localSyncAnswerPath = "/v1/sync/answer"

	syncAskTTL        = 2 * time.Minute
	syncAskDeclineTTL = 10 * time.Minute
	syncAskLimit      = 8
	syncAskRate       = time.Second
	syncAskBodyLimit  = 1024
)

type syncAsk struct {
	id          string
	fingerprint string
	name        string
	lastPoll    time.Time
}

type syncAskDecline struct {
	until time.Time
}

// syncAskState is in-memory only and a leaf lock (never acquires daemon.mu).
type syncAskState struct {
	mu       sync.Mutex
	pending  map[string]*syncAsk       // by peer fingerprint (at most 1 per peer, max 8 total)
	declined map[string]syncAskDecline // by fingerprint+"\x00"+name
	lastCall map[string]time.Time      // by peer fingerprint
}

type homeSyncAsk struct {
	ID          string `json:"id"`
	Peer        string `json:"peer"`
	Label       string `json:"label"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name"`
}

func (s *syncAskState) sweepLocked(now time.Time) {
	for pin, a := range s.pending {
		if now.Sub(a.lastPoll) >= syncAskTTL {
			delete(s.pending, pin)
		}
	}
	for k, d := range s.declined {
		if !now.Before(d.until) {
			delete(s.declined, k)
		}
	}
	if len(s.lastCall) >= 512 {
		for pin, at := range s.lastCall {
			if now.Sub(at) >= syncAskTTL {
				delete(s.lastCall, pin)
			}
		}
	}
}

func (s *syncAskState) snapshot(now time.Time) []syncAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked(now)
	if len(s.pending) == 0 {
		return nil
	}
	out := make([]syncAsk, 0, len(s.pending))
	for _, a := range s.pending {
		out = append(out, *a)
	}
	return out
}

func (s *syncAskState) forgetPeer(pin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.pending, pin)
	delete(s.lastCall, pin)
	prefix := pin + "\x00"
	for k := range s.declined {
		if len(k) > len(prefix) && k[:len(prefix)] == prefix {
			delete(s.declined, k)
		}
	}
}

func (d *daemon) receiveSyncAsk(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	if runtime.GOOS == "android" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost || r.URL.ForceQuery || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, syncAskBodyLimit)
	var q struct {
		Name string `json:"name"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF || !grantName.MatchString(q.Name) {
		http.Error(w, "invalid sync ask", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	_, _, ok := d.findPeerByFingerprintLocked(pin)
	_, blocked := d.data.BlockedPeers[pin]
	g, hasGrant := d.data.Grants[q.Name]
	allowed := ok && !blocked && hasGrant && g.Fingerprint == pin
	d.mu.Unlock()
	if !ok || blocked {
		http.Error(w, "not paired", http.StatusForbidden)
		return
	}

	now := time.Now()
	s := &d.syncAsks
	s.mu.Lock()
	s.sweepLocked(now)
	if prev := s.lastCall[pin]; !prev.IsZero() && now.Sub(prev) < syncAskRate {
		s.mu.Unlock()
		http.Error(w, "too many sync requests", http.StatusTooManyRequests)
		return
	}
	if s.lastCall == nil {
		s.lastCall = map[string]time.Time{}
	}
	s.lastCall[pin] = now
	if allowed {
		delete(s.pending, pin)
		s.mu.Unlock()
		emit(w, map[string]string{"state": "allowed"})
		return
	}
	if dec, isDeclined := s.declined[pin+"\x00"+q.Name]; isDeclined && now.Before(dec.until) {
		s.mu.Unlock()
		emit(w, map[string]string{"state": "declined"})
		return
	}
	if s.pending == nil {
		s.pending = map[string]*syncAsk{}
	}
	if existing, exists := s.pending[pin]; exists && existing.name == q.Name {
		existing.lastPoll = now
	} else {
		if !exists && len(s.pending) >= syncAskLimit {
			s.mu.Unlock()
			http.Error(w, "too many pending sync requests", http.StatusTooManyRequests)
			return
		}
		s.pending[pin] = &syncAsk{id: random(), fingerprint: pin, name: q.Name, lastPoll: now}
	}
	s.mu.Unlock()
	emit(w, map[string]string{"state": "waiting"})
}

func (d *daemon) controlSyncAsk(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid sync ask request", http.StatusBadRequest)
		return
	}
	var q struct {
		Peer        string `json:"peer"`
		Fingerprint string `json:"fingerprint"`
		Name        string `json:"name"`
	}
	if !decode(w, r, &q) {
		return
	}
	if validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Fingerprint) || !grantName.MatchString(q.Name) {
		http.Error(w, "invalid sync ask request", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	p, ok := d.data.Peers[q.Peer]
	d.mu.Unlock()
	if !ok || p.Fingerprint != q.Fingerprint {
		http.Error(w, "paired device changed", http.StatusConflict)
		return
	}
	payload, err := json.Marshal(struct {
		Name string `json:"name"`
	}{q.Name})
	if err != nil {
		http.Error(w, "invalid sync ask request", http.StatusBadRequest)
		return
	}
	c, tr := d.clipboardPeerClient(q.Fingerprint)
	defer tr.CloseIdleConnections()
	tr.MaxResponseHeaderBytes = 4 << 10
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = 4 * time.Second
	tr.TLSHandshakeTimeout = 4 * time.Second
	c.Timeout = 5 * time.Second

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	for _, route := range d.sendRoutes(ctx, p) {
		if !permittedProbeEndpoint(route) {
			continue
		}
		dial := d.dialRoute(q.Fingerprint, 2*time.Second)
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx, "tcp", route)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(route, peerSyncAskPath), bytes.NewReader(payload))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := c.Do(req)
		if err != nil {
			continue
		}
		if res.StatusCode == http.StatusNotFound {
			res.Body.Close()
			emit(w, map[string]string{"state": "unsupported"})
			return
		}
		if res.StatusCode != http.StatusOK {
			res.Body.Close()
			http.Error(w, "sync request rejected", res.StatusCode)
			return
		}
		var reply struct {
			State string `json:"state"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, syncAskBodyLimit)).Decode(&reply)
		res.Body.Close()
		if err != nil || (reply.State != "waiting" && reply.State != "allowed" && reply.State != "declined") {
			http.Error(w, "invalid peer reply", http.StatusBadGateway)
			return
		}
		emit(w, map[string]string{"state": reply.State})
		return
	}
	emit(w, map[string]string{"state": "away"})
}

func (d *daemon) controlSyncAnswer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid sync answer request", http.StatusBadRequest)
		return
	}
	var q struct {
		ID     string `json:"id"`
		Accept *bool  `json:"accept"`
		Root   string `json:"root"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.Accept == nil || !validReceivingFingerprint(q.ID) {
		http.Error(w, "invalid sync answer request", http.StatusBadRequest)
		return
	}
	now := time.Now()
	s := &d.syncAsks
	s.mu.Lock()
	s.sweepLocked(now)
	var found syncAsk
	ok := false
	for _, a := range s.pending {
		if a.id == q.ID {
			found, ok = *a, true
			break
		}
	}
	if !ok {
		s.mu.Unlock()
		http.Error(w, "sync request is gone", http.StatusNotFound)
		return
	}
	if !*q.Accept {
		delete(s.pending, found.fingerprint)
		if s.declined == nil {
			s.declined = map[string]syncAskDecline{}
		}
		s.declined[found.fingerprint+"\x00"+found.name] = syncAskDecline{until: now.Add(syncAskDeclineTTL)}
		s.mu.Unlock()
		emit(w, map[string]string{"state": "declined"})
		return
	}
	s.mu.Unlock()

	d.mu.Lock()
	peerName, _, peerOK := d.findPeerByFingerprintLocked(found.fingerprint)
	d.mu.Unlock()
	if !peerOK {
		s.mu.Lock()
		if cur := s.pending[found.fingerprint]; cur != nil && cur.id == found.id {
			delete(s.pending, found.fingerprint)
		}
		s.mu.Unlock()
		http.Error(w, "paired device changed", http.StatusConflict)
		return
	}
	// Reuse the exact grant validation and save path; keep the ask on error.
	if _, status, msg := d.createSyncGrant(SyncGrant{Name: found.name, Peer: peerName, Root: q.Root}, true, found.fingerprint); status != 0 {
		http.Error(w, msg, status)
		return
	}
	s.mu.Lock()
	if cur := s.pending[found.fingerprint]; cur != nil && cur.id == found.id {
		delete(s.pending, found.fingerprint)
	}
	delete(s.declined, found.fingerprint+"\x00"+found.name)
	s.mu.Unlock()
	emit(w, map[string]string{"state": "allowed"})
}
