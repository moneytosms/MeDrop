package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	peerSyncPrepareBatchPath   = "/peer/v1/sync/prepare-create-batch"
	peerSyncApplyBatchPath     = "/peer/v1/sync/apply-create-batch"
	syncCreateBatchIndexHeader = "X-Sync-Create-Index"
	syncCreateBatchMax         = 8
	syncCreateBatchPlans       = 4
)

type syncCreateBatchItem struct {
	Name   string `json:"relative_path"`
	Size   *int64 `json:"size_bytes"`
	SHA256 string `json:"sha256"`
}
type syncCreateBatchSelection struct {
	Grant    string                `json:"grant"`
	Revision string                `json:"grant_revision"`
	Items    []syncCreateBatchItem `json:"items"`
}
type syncCreateBatchOffer struct {
	syncCreateBatchSelection
	Token     string    `json:"token"`
	Expiry    time.Time `json:"expires_at"`
	ResultIDs []string  `json:"result_ids"`
}
type syncCreateBatch struct {
	offer   syncCreateBatchOffer
	grant   SyncGrant
	pin     string
	dir     *os.File
	next    int
	busy    bool
	expired bool
	timer   *time.Timer
}
type syncCreateBatches struct {
	mu      sync.Mutex
	pending map[string]*syncCreateBatch
	closed  bool
}

func (s *syncCreateBatches) add(p *syncCreateBatch) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(s.pending) >= syncCreateBatchPlans || s.pending[p.offer.Token] != nil {
		return false
	}
	if s.pending == nil {
		s.pending = make(map[string]*syncCreateBatch)
	}
	s.pending[p.offer.Token] = p
	p.timer = time.AfterFunc(time.Until(p.offer.Expiry), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending[p.offer.Token] != p {
			return
		}
		p.expired = true
		if !p.busy {
			s.drop(p)
		}
	})
	return true
}

func (s *syncCreateBatches) drop(p *syncCreateBatch) {
	delete(s.pending, p.offer.Token)
	p.timer.Stop()
	_ = p.dir.Close()
}

// An authenticated dismissal releases only idle reservations. It cannot
// interrupt a claimed item, roll back files or change a historical receipt.
func (s *syncCreateBatches) cancelIdle(token, pin string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.pending[token]; p != nil && p.pin == pin && !p.busy {
		s.drop(p)
	}
}

func cancelSyncBatchToken(r *http.Request) (string, bool) {
	token := singleReviewHeader(r.Header, syncCreateTokenHeader)
	return token, validReceivingFingerprint(token) && r.ContentLength == 0 && len(r.TransferEncoding) == 0 &&
		len(r.Header.Values(syncCreateBatchIndexHeader)) == 0
}

func (s *syncCreateBatches) claim(token, pin string, index int) *syncCreateBatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending[token]
	if p == nil || p.pin != pin || p.expired || !time.Now().Before(p.offer.Expiry) {
		return nil
	}
	if p.busy || index != p.next {
		// An authenticated caller may not start another item or replay an index.
		p.expired = true
		if !p.busy {
			s.drop(p)
		}
		return nil
	}
	p.busy = true
	return p
}
func (s *syncCreateBatches) finish(p *syncCreateBatch, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p.busy = false
	p.next++
	if !ok || p.expired || p.next >= len(p.offer.Items) || !time.Now().Before(p.offer.Expiry) {
		s.drop(p)
	}
}
func (s *syncCreateBatches) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for _, p := range s.pending {
		p.expired = true
		if !p.busy {
			s.drop(p)
		}
	}
}

// Walk a bounded JSON value to reject duplicate object keys before typed decode.
func uniqueSyncBatchJSON(d *json.Decoder, depth int) bool {
	if depth > 4 {
		return false
	}
	t, e := d.Token()
	if e != nil {
		return false
	}
	switch t {
	case json.Delim('{'):
		seen := map[string]bool{}
		for d.More() {
			key, e := d.Token()
			k, ok := key.(string)
			if e != nil || !ok || seen[strings.ToLower(k)] || !uniqueSyncBatchJSON(d, depth+1) {
				return false
			}
			seen[strings.ToLower(k)] = true
		}
		end, e := d.Token()
		return e == nil && end == json.Delim('}')
	case json.Delim('['):
		for d.More() {
			if !uniqueSyncBatchJSON(d, depth+1) {
				return false
			}
		}
		end, e := d.Token()
		return e == nil && end == json.Delim(']')
	default:
		return true
	}
}

func parseSyncCreateBatch(body io.Reader) (syncCreateBatchSelection, bool) {
	var q syncCreateBatchSelection
	raw, err := io.ReadAll(body)
	if err != nil || !utf8.Valid(raw) {
		return q, false
	}
	rawCheck := json.NewDecoder(bytes.NewReader(raw))
	if !uniqueSyncBatchJSON(rawCheck, 0) || rawCheck.Decode(new(any)) != io.EOF {
		return q, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || len(q.Items) < 2 || len(q.Items) > syncCreateBatchMax ||
		!grantName.MatchString(q.Grant) || !validReceivingFingerprint(q.Revision) {
		return q, false
	}
	var total int64
	seen := map[string]bool{}
	for _, i := range q.Items {
		// Reject case-only duplicates even on case-sensitive mounts.
		name := strings.ToLower(i.Name)
		if i.Size == nil || *i.Size < 0 || *i.Size > syncCreateMaxBytes-total || !reviewCreateBasename(i.Name) ||
			!validReceivingFingerprint(i.SHA256) || seen[name] {
			return q, false
		}
		seen[name] = true
		total += *i.Size
	}
	return q, true
}

func (d *daemon) receiveSyncCreateBatch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	method := http.MethodPost
	if r.URL.Path == peerSyncApplyBatchPath {
		method = http.MethodPut
	}
	canceling := r.URL.Path == peerSyncPrepareBatchPath && r.Method == http.MethodDelete
	if r.Method != method && !canceling {
		allow := method
		if method == http.MethodPost {
			allow = "POST, DELETE"
		}
		w.Header().Set("Allow", allow)
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "query not allowed", 400)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "forbidden", 403)
		return
	}
	if !guardedCreateSupported {
		http.Error(w, "reviewed batch unavailable on this platform", 501)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		http.Error(w, "busy", 429)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	if canceling {
		token, ok := cancelSyncBatchToken(r)
		if !ok {
			http.Error(w, "invalid review dismissal", http.StatusBadRequest)
			return
		}
		d.syncCreateBatches.cancelIdle(token, pin)
		// Do not reveal whether an idle token belonged to this peer.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if method == http.MethodPost {
		d.prepareSyncCreateBatch(w, r, pin)
		return
	}
	d.applySyncCreateBatch(w, r, pin)
}

func (d *daemon) prepareSyncCreateBatch(w http.ResponseWriter, r *http.Request, pin string) {
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		http.Error(w, "bounded review unavailable", 503)
		return
	}
	q, ok := parseSyncCreateBatch(http.MaxBytesReader(w, r.Body, 8<<10))
	if !ok {
		http.Error(w, "invalid reviewed batch", 400)
		return
	}
	selector := syncCreateSelection{Grant: q.Grant, Revision: q.Revision}
	d.mu.Lock()
	grant, ok := d.reviewedCreateGrant(selector, pin)
	d.mu.Unlock()
	if !ok {
		http.Error(w, "grant unavailable or changed", 409)
		return
	}
	dir, err := d.guardedCreateRoot(grant)
	if err != nil {
		if errors.Is(err, errGuardedCreateUnsupported) {
			http.Error(w, errGuardedCreateUnsupported.Error(), 501)
		} else {
			http.Error(w, "destination unavailable", 409)
		}
		return
	}
	owned := true
	defer func() {
		if owned {
			_ = dir.Close()
		}
	}()
	for _, i := range q.Items {
		if !guardedCreateAbsent(dir, i.Name) {
			http.Error(w, "destination absence not confirmed", 409)
			return
		}
	}
	d.mu.Lock()
	current, ok := d.reviewedCreateGrant(selector, pin)
	ok = ok && current == grant && r.Context().Err() == nil
	d.mu.Unlock()
	if !ok {
		http.Error(w, "grant unavailable or changed", 409)
		return
	}
	offer := syncCreateBatchOffer{syncCreateBatchSelection: q, Token: random(), Expiry: time.Now().Add(guardedCreateTTL)}
	for range q.Items {
		offer.ResultIDs = append(offer.ResultIDs, random()[:32])
	}
	p := &syncCreateBatch{offer: offer, pin: pin, grant: grant, dir: dir}
	if !d.syncCreateBatches.add(p) {
		http.Error(w, "reviewed batches busy", 429)
		return
	}
	owned = false
	offer.Expiry = offer.Expiry.UTC()
	emit(w, offer)
}

func (d *daemon) applySyncCreateBatch(w http.ResponseWriter, r *http.Request, pin string) {
	token := singleReviewHeader(r.Header, syncCreateTokenHeader)
	raw := singleReviewHeader(r.Header, syncCreateBatchIndexHeader)
	index, err := strconv.Atoi(raw)
	if !validReceivingFingerprint(token) || err != nil || index < 0 || index >= syncCreateBatchMax || strconv.Itoa(index) != raw {
		http.Error(w, "invalid batch item", 400)
		return
	}
	p := d.syncCreateBatches.claim(token, pin, index)
	if p == nil {
		http.Error(w, "batch item unavailable", 409)
		return
	}
	i := p.offer.Items[index]
	record := &syncCreateRecord{syncCreateSelection: syncCreateSelection{Grant: p.offer.Grant, Revision: p.offer.Revision, Name: i.Name, Size: *i.Size, SHA256: i.SHA256},
		pin: pin, grant: p.grant, dir: p.dir, resultID: p.offer.ResultIDs[index], expires: p.offer.Expiry}
	if !d.applyGuardedSyncCreateRecord(w, r, record, func() { d.syncCreateBatches.finish(p, true) }) {
		d.syncCreateBatches.finish(p, false)
	}
}
