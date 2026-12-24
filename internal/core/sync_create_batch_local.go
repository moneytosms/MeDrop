package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	localPrepareCreateBatch = "/v1/sync/prepare-create-batch"
	localApplyCreateBatch   = "/v1/sync/apply-create-batch"
	localPeerPrepareBatch   = "/peer/v1/sync/prepare-create-batch"
	localPeerApplyBatch     = "/peer/v1/sync/apply-create-batch"
	localBatchIndexHeader   = "X-Sync-Create-Index"
	localBatchLimit         = 4
	localBatchMaxItems      = 8
	localBatchJSONLimit     = 8 << 10
)

type localCreateBatchItem struct {
	Path   string `json:"relative_path"`
	Size   *int64 `json:"size_bytes"`
	Digest string `json:"sha256"`
}

type localCreateBatchPlan struct {
	Grant    string                 `json:"grant"`
	Revision string                 `json:"grant_revision"`
	Items    []localCreateBatchItem `json:"items"`
}

type localCreateBatchRequest struct {
	Peer string `json:"peer"`
	Pin  string `json:"target_fingerprint"`
	localCreateBatchPlan
}

type localCreateBatchOffer struct {
	localCreateBatchPlan
	Token   string    `json:"token"`
	Expires time.Time `json:"expires_at"`
	IDs     []string  `json:"result_ids"`
}

type localCreateBatchTicket struct {
	selection localCreateBatchRequest
	address   string
	peerToken string
	expires   time.Time
	next      int
	inFlight  bool
	aborted   bool
}

type localCreateBatches struct {
	mu      sync.Mutex
	pending int
	plans   map[string]*localCreateBatchTicket
}

func validLocalCreateBatch(p localCreateBatchPlan) bool {
	if !grantName.MatchString(p.Grant) || !validReceivingFingerprint(p.Revision) ||
		len(p.Items) < 2 || len(p.Items) > localBatchMaxItems {
		return false
	}
	seen := make(map[string]bool, len(p.Items))
	var total int64
	for _, item := range p.Items {
		if !reviewCreateBasename(item.Path) || seen[item.Path] || item.Size == nil ||
			*item.Size < 0 || *item.Size > syncCreateMaxBytes-total || !validReceivingFingerprint(item.Digest) {
			return false
		}
		seen[item.Path] = true
		total += *item.Size
	}
	return true
}

func sameLocalCreateBatch(a, b localCreateBatchPlan) bool {
	return a.Grant == b.Grant && a.Revision == b.Revision &&
		slices.EqualFunc(a.Items, b.Items, func(x, y localCreateBatchItem) bool {
			return x.Path == y.Path && x.Digest == y.Digest && x.Size != nil && y.Size != nil && *x.Size == *y.Size
		})
}

func validLocalBatchResultIDs(ids []string, n int) bool {
	if len(ids) != n {
		return false
	}
	seen := make(map[string]bool, n)
	for _, id := range ids {
		if !validSyncCreateResultID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// The normal JSON decoder rejects unknown fields but accepts duplicate keys.
// Reject duplicates too before accepting a selection or the peer's echo.
func decodeLocalBatchJSON(raw []byte, dst any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var visit func(int) bool
	visit = func(depth int) bool {
		if depth > 5 {
			return false
		}
		t, err := dec.Token()
		if err != nil {
			return false
		}
		switch t {
		case json.Delim('{'):
			seen := map[string]bool{}
			for dec.More() {
				key, err := dec.Token()
				name, ok := key.(string)
				if err != nil || !ok || name != strings.ToLower(name) || seen[name] {
					return false
				}
				seen[name] = true
				if !visit(depth + 1) {
					return false
				}
			}
		case json.Delim('['):
			for dec.More() {
				if !visit(depth + 1) {
					return false
				}
			}
		default:
			return true
		}
		_, err = dec.Token()
		return err == nil
	}
	if !visit(0) {
		return false
	}
	return decodeLocalSyncCreateJSON(bytes.NewReader(raw), dst)
}

func (s *localCreateBatches) reserve(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, p := range s.plans {
		if !p.inFlight && !now.Before(p.expires) {
			delete(s.plans, token)
		}
	}
	if s.pending+len(s.plans) >= localBatchLimit {
		return false
	}
	s.pending++
	return true
}

func (s *localCreateBatches) finishPrepare(token string, p *localCreateBatchTicket) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending--
	if p == nil {
		return false
	}
	if s.plans == nil {
		s.plans = make(map[string]*localCreateBatchTicket)
	}
	if _, exists := s.plans[token]; exists {
		return false
	}
	s.plans[token] = p
	return true
}

func (s *localCreateBatches) take(token string, index int, size int64, now time.Time) (*localCreateBatchTicket, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plans[token]
	if p == nil {
		return nil, false
	}
	if p.inFlight {
		p.aborted = true
		return nil, false
	}
	if !now.Before(p.expires) || index != p.next || index < 0 || index >= len(p.selection.Items) ||
		size != *p.selection.Items[index].Size {
		delete(s.plans, token)
		return nil, false
	}
	p.inFlight = true
	return p, true
}

func (s *localCreateBatches) cancelIdle(token string) *localCreateBatchTicket {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plans[token]
	if p == nil || p.inFlight {
		return nil
	}
	delete(s.plans, token)
	return p
}

func (s *localCreateBatches) abort(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.plans[token]
	if p == nil {
		return
	}
	if p.inFlight {
		p.aborted = true
	} else {
		delete(s.plans, token)
	}
}

func (s *localCreateBatches) finishItem(token string, p *localCreateBatchTicket, succeeded bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plans[token] != p {
		return
	}
	if !succeeded || p.aborted || !now.Before(p.expires) || p.next+1 == len(p.selection.Items) {
		delete(s.plans, token)
		return
	}
	p.next++
	p.inFlight = false
}

func (d *daemon) pairedLocalBatch(q localCreateBatchRequest) (Peer, bool) {
	return d.pairedTargetForSyncCreate(localSyncCreateSelection{Peer: q.Peer, Pin: q.Pin})
}

func (d *daemon) controlReviewedCreateBatch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid reviewed batch request", http.StatusBadRequest)
		return
	}
	if !guardedCreateSupported {
		http.Error(w, "reviewed batch unavailable on this platform", http.StatusNotImplemented)
		return
	}
	if r.URL.Path == localPrepareCreateBatch {
		if r.Method == http.MethodDelete {
			d.controlCancelCreateBatch(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d.controlPrepareCreateBatch(w, r)
		return
	}
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", http.MethodPut)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	d.controlApplyCreateBatch(w, r)
}

// The local receipt acknowledges dismissal of the request, not delivery of
// a peer cancellation. An unreachable or older peer expires the plan normally.
func (d *daemon) controlCancelCreateBatch(w http.ResponseWriter, r *http.Request) {
	token, ok := cancelSyncBatchToken(r)
	if !ok {
		http.Error(w, "invalid review dismissal", http.StatusBadRequest)
		return
	}
	p := d.localCreateBatches.cancelIdle(token)
	if p != nil && time.Now().Before(p.expires) {
		peer, paired := d.pairedLocalBatch(p.selection)
		if paired && peer.Address == p.address {
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodDelete, peerURL(p.address, localPeerPrepareBatch), nil)
			if err == nil {
				req.Header.Set(syncCreateTokenHeader, p.peerToken)
				client, transport := d.clipboardPeerClient(p.selection.Pin)
				defer transport.CloseIdleConnections()
				if res, err := client.Do(req); err == nil {
					_ = res.Body.Close()
				}
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *daemon) controlPrepareCreateBatch(w http.ResponseWriter, r *http.Request) {
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		http.Error(w, "bounded review unavailable", http.StatusServiceUnavailable)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, localBatchJSONLimit))
	var q localCreateBatchRequest
	if err != nil || !decodeLocalBatchJSON(raw, &q) || !validLocalCreateBatch(q.localCreateBatchPlan) ||
		validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Pin) {
		http.Error(w, "invalid reviewed batch selection", http.StatusBadRequest)
		return
	}
	p, paired := d.pairedLocalBatch(q)
	if !paired {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	if !d.localCreateBatches.reserve(time.Now()) {
		http.Error(w, "too many pending batch reviews", http.StatusTooManyRequests)
		return
	}
	finished := false
	defer func() {
		if !finished {
			d.localCreateBatches.finishPrepare("", nil)
		}
	}()
	raw, err = json.Marshal(q.localCreateBatchPlan)
	if err != nil {
		http.Error(w, "could not prepare reviewed batch", http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, localPeerPrepareBatch), bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "recipient cannot prepare this batch", http.StatusConflict)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client, transport := d.clipboardPeerClient(q.Pin)
	defer transport.CloseIdleConnections()
	res, err := client.Do(req)
	if err != nil {
		http.Error(w, "recipient cannot prepare this batch", http.StatusConflict)
		return
	}
	defer res.Body.Close()
	var offer localCreateBatchOffer
	reply, err := io.ReadAll(io.LimitReader(res.Body, localBatchJSONLimit+1))
	now := time.Now()
	if res.StatusCode != http.StatusOK || err != nil || len(reply) > localBatchJSONLimit ||
		!decodeLocalBatchJSON(reply, &offer) || ctx.Err() != nil ||
		!sameLocalCreateBatch(offer.localCreateBatchPlan, q.localCreateBatchPlan) ||
		!validReceivingFingerprint(offer.Token) || offer.Expires.Before(now.Add(5*time.Second)) ||
		offer.Expires.After(now.Add(3*time.Minute)) || !validLocalBatchResultIDs(offer.IDs, len(q.Items)) {
		http.Error(w, "recipient cannot prepare this batch", http.StatusConflict)
		return
	}
	current, paired := d.pairedLocalBatch(q)
	if !paired || current.Address != p.Address {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		http.Error(w, "could not prepare reviewed batch", http.StatusInternalServerError)
		return
	}
	token := hex.EncodeToString(nonce[:])
	if token == offer.Token {
		http.Error(w, "could not prepare reviewed batch", http.StatusInternalServerError)
		return
	}
	finished = true
	if !d.localCreateBatches.finishPrepare(token, &localCreateBatchTicket{selection: q, address: p.Address, peerToken: offer.Token, expires: offer.Expires}) {
		http.Error(w, "could not prepare reviewed batch", http.StatusInternalServerError)
		return
	}
	emit(w, struct {
		localCreateBatchRequest
		Token   string    `json:"token"`
		Expires time.Time `json:"expires_at"`
		IDs     []string  `json:"result_ids"`
	}{q, token, offer.Expires, offer.IDs})
}

func (d *daemon) controlApplyCreateBatch(w http.ResponseWriter, r *http.Request) {
	token := singleReviewHeader(r.Header, syncCreateTokenHeader)
	indexValue := singleReviewHeader(r.Header, localBatchIndexHeader)
	index, err := strconv.Atoi(indexValue)
	if !validReceivingFingerprint(token) {
		http.Error(w, "invalid reviewed batch item", http.StatusBadRequest)
		return
	}
	if err != nil || indexValue != strconv.Itoa(index) || index < 0 || index >= localBatchMaxItems ||
		r.ContentLength < 0 || r.ContentLength > syncCreateMaxBytes || len(r.TransferEncoding) != 0 {
		d.localCreateBatches.abort(token)
		http.Error(w, "invalid reviewed batch item", http.StatusBadRequest)
		return
	}
	ticket, ok := d.localCreateBatches.take(token, index, r.ContentLength, time.Now())
	if !ok {
		http.Error(w, "batch review is no longer available", http.StatusConflict)
		return
	}
	succeeded := false
	defer func() { d.localCreateBatches.finishItem(token, ticket, succeeded, time.Now()) }()
	p, paired := d.pairedLocalBatch(ticket.selection)
	if !paired || p.Address != ticket.address {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	deadline := time.Now().Add(35 * time.Second)
	if ticket.expires.Before(deadline) {
		deadline = ticket.expires
	}
	controller := http.NewResponseController(w)
	if controller.SetReadDeadline(deadline) != nil {
		http.Error(w, "bounded upload unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	var body io.ReadCloser = http.NoBody
	if r.ContentLength > 0 {
		// The expired read deadline below would cancel the next request here.
		w.Header().Set("Connection", "close")
		forward := &localSyncCreateBody{reader: r.Body}
		defer func() {
			_ = controller.SetReadDeadline(time.Now())
			_ = forward.Close()
		}()
		body = forward
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, peerURL(p.Address, localPeerApplyBatch), body)
	if err != nil || ctx.Err() != nil {
		http.Error(w, "batch review is no longer available", http.StatusConflict)
		return
	}
	req.ContentLength = r.ContentLength
	req.Header.Set(syncCreateTokenHeader, ticket.peerToken)
	req.Header.Set(localBatchIndexHeader, indexValue)
	req.Header.Set("Expect", "100-continue")
	client, transport := d.clipboardPeerClient(ticket.selection.Pin)
	client.Timeout = 35 * time.Second
	transport.ExpectContinueTimeout = time.Second
	defer transport.CloseIdleConnections()
	const unknown = "batch item could not be confirmed; check its result before taking further action"
	res, err := client.Do(req)
	if err != nil {
		http.Error(w, unknown, http.StatusConflict)
		return
	}
	defer res.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(res.Body, localBatchJSONLimit+1))
	var ack struct {
		Created bool `json:"created"`
	}
	current, paired := d.pairedLocalBatch(ticket.selection)
	if err != nil || ctx.Err() != nil || !paired || current.Address != p.Address || res.StatusCode != http.StatusCreated ||
		len(reply) > localBatchJSONLimit || !decodeLocalBatchJSON(reply, &ack) || !ack.Created {
		http.Error(w, unknown, http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	succeeded = json.NewEncoder(w).Encode(ack) == nil && ctx.Err() == nil
}
