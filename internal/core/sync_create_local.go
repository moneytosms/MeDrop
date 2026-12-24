package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	localSyncPrepareCreatePath = "/v1/sync/prepare-create"
	localSyncApplyCreatePath   = "/v1/sync/apply-create"
	localSyncCreateLimit       = 16
	localSyncCreateBodyLimit   = 4096
)

type localSyncCreatePlan struct {
	Grant    string `json:"grant"`
	Revision string `json:"grant_revision"`
	Name     string `json:"relative_path"`
	Size     *int64 `json:"size_bytes"`
	Digest   string `json:"sha256"`
}

type localSyncCreateSelection struct {
	Peer string `json:"peer"`
	Pin  string `json:"target_fingerprint"`
	localSyncCreatePlan
}

type localSyncCreateOffer struct {
	localSyncCreatePlan
	Token   string    `json:"token"`
	Expires time.Time `json:"expires_at"`
}

type localSyncCreateTicket struct {
	localSyncCreateSelection
	Address   string
	PeerToken string
	Expires   time.Time
}

func validLocalSyncCreateSelection(q localSyncCreateSelection) bool {
	return validConfigPeerName(q.Peer) == nil && validReceivingFingerprint(q.Pin) &&
		grantName.MatchString(q.Grant) && validReceivingFingerprint(q.Revision) && reviewCreateBasename(q.Name) &&
		q.Size != nil && *q.Size >= 0 && *q.Size <= syncCreateMaxBytes && validReceivingFingerprint(q.Digest)
}

func decodeLocalSyncCreateJSON(body io.Reader, dst any) bool {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst) == nil && dec.Decode(new(any)) == io.EOF
}

func (d *daemon) controlReviewedSyncCreate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid reviewed sync request", http.StatusBadRequest)
		return
	}
	if r.URL.Path == localSyncPrepareCreatePath {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d.controlPrepareSyncCreate(w, r)
		return
	}
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", http.MethodPut)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	d.controlApplySyncCreate(w, r)
}

func (d *daemon) pairedTargetForSyncCreate(q localSyncCreateSelection) (Peer, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, paired := d.data.Peers[q.Peer]
	return p, paired && p.Fingerprint == q.Pin
}

func (d *daemon) reserveLocalSyncCreate(now time.Time) bool {
	d.syncCreateLocalMu.Lock()
	defer d.syncCreateLocalMu.Unlock()
	for token, t := range d.syncCreateLocal {
		if !now.Before(t.Expires) {
			delete(d.syncCreateLocal, token)
		}
	}
	if len(d.syncCreateLocal)+d.syncCreateLocalBusy >= localSyncCreateLimit {
		return false
	}
	d.syncCreateLocalBusy++
	return true
}

func (d *daemon) releaseLocalSyncCreate() {
	d.syncCreateLocalMu.Lock()
	d.syncCreateLocalBusy--
	d.syncCreateLocalMu.Unlock()
}

func (d *daemon) controlPrepareSyncCreate(w http.ResponseWriter, r *http.Request) {
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		http.Error(w, "bounded review unavailable", http.StatusServiceUnavailable)
		return
	}
	var q localSyncCreateSelection
	if !decodeLocalSyncCreateJSON(http.MaxBytesReader(w, r.Body, localSyncCreateBodyLimit), &q) ||
		!validLocalSyncCreateSelection(q) {
		http.Error(w, "invalid create selection", http.StatusBadRequest)
		return
	}
	p, paired := d.pairedTargetForSyncCreate(q)
	if !paired {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	if !d.reserveLocalSyncCreate(time.Now()) {
		http.Error(w, "too many pending create reviews", http.StatusTooManyRequests)
		return
	}
	released := false
	defer func() {
		if !released {
			d.releaseLocalSyncCreate()
		}
	}()
	raw, err := json.Marshal(q.localSyncCreatePlan)
	if err != nil {
		http.Error(w, "could not prepare reviewed create", http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	out, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, peerSyncPrepareCreatePath), bytes.NewReader(raw))
	if err != nil {
		http.Error(w, "recipient cannot prepare this create", http.StatusConflict)
		return
	}
	out.Header.Set("Content-Type", "application/json")
	wantResult := singleReviewHeader(r.Header, syncCreateResultRequestHeader) == "1"
	if wantResult {
		out.Header.Set(syncCreateResultRequestHeader, "1")
	}
	c, transport := d.clipboardPeerClient(q.Pin)
	defer transport.CloseIdleConnections()
	res, err := c.Do(out)
	if err != nil {
		http.Error(w, "recipient cannot prepare this create", http.StatusConflict)
		return
	}
	defer res.Body.Close()
	var offer localSyncCreateOffer
	received, readErr := io.ReadAll(io.LimitReader(res.Body, localSyncCreateBodyLimit+1))
	now := time.Now()
	if res.StatusCode != http.StatusOK || readErr != nil || len(received) > localSyncCreateBodyLimit ||
		!decodeLocalSyncCreateJSON(bytes.NewReader(received), &offer) || ctx.Err() != nil ||
		!validReceivingFingerprint(offer.Token) || offer.Expires.Before(now.Add(5*time.Second)) ||
		offer.Expires.After(now.Add(3*time.Minute)) || offer.Grant != q.Grant || offer.Revision != q.Revision ||
		offer.Name != q.Name || offer.Size == nil || *offer.Size != *q.Size || offer.Digest != q.Digest {
		http.Error(w, "recipient cannot prepare this create", http.StatusConflict)
		return
	}
	current, stillPaired := d.pairedTargetForSyncCreate(q)
	if !stillPaired || current.Address != p.Address {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		http.Error(w, "could not prepare reviewed create", http.StatusInternalServerError)
		return
	}
	token := hex.EncodeToString(random[:])
	d.syncCreateLocalMu.Lock()
	if d.syncCreateLocal == nil {
		d.syncCreateLocal = make(map[string]localSyncCreateTicket)
	}
	if _, exists := d.syncCreateLocal[token]; exists {
		d.syncCreateLocalMu.Unlock()
		http.Error(w, "could not prepare reviewed create", http.StatusInternalServerError)
		return
	}
	d.syncCreateLocal[token] = localSyncCreateTicket{localSyncCreateSelection: q, Address: p.Address, PeerToken: offer.Token, Expires: offer.Expires}
	d.syncCreateLocalBusy--
	released = true
	d.syncCreateLocalMu.Unlock()
	if id := singleReviewHeader(res.Header, syncCreateResultIDHeader); wantResult && validSyncCreateResultID(id) {
		w.Header().Set(syncCreateResultIDHeader, id)
	}
	emit(w, struct {
		localSyncCreateSelection
		Token   string    `json:"token"`
		Expires time.Time `json:"expires_at"`
	}{q, token, offer.Expires})
}

func (d *daemon) consumeLocalSyncCreate(token string, size int64) (localSyncCreateTicket, bool) {
	d.syncCreateLocalMu.Lock()
	defer d.syncCreateLocalMu.Unlock()
	t, found := d.syncCreateLocal[token]
	if !found {
		return t, false
	}
	if !time.Now().Before(t.Expires) {
		delete(d.syncCreateLocal, token)
		return t, false
	}
	if size != *t.Size {
		return t, false
	}
	delete(d.syncCreateLocal, token)
	d.syncCreateLocalBusy++
	return t, true
}

func (d *daemon) controlApplySyncCreate(w http.ResponseWriter, r *http.Request) {
	token := singleReviewHeader(r.Header, syncCreateTokenHeader)
	if !validReceivingFingerprint(token) || r.ContentLength < 0 ||
		r.ContentLength > syncCreateMaxBytes || len(r.TransferEncoding) != 0 {
		http.Error(w, "invalid reviewed create payload", http.StatusBadRequest)
		return
	}
	t, ready := d.consumeLocalSyncCreate(token, r.ContentLength)
	if !ready {
		http.Error(w, "review is no longer available", http.StatusConflict)
		return
	}
	defer d.releaseLocalSyncCreate()
	p, paired := d.pairedTargetForSyncCreate(t.localSyncCreateSelection)
	if !paired || p.Address != t.Address {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	deadline := time.Now().Add(35 * time.Second)
	if t.Expires.Before(deadline) {
		deadline = t.Expires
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
			// Prevent an in-flight transport read from outliving this handler.
			_ = controller.SetReadDeadline(time.Now())
			_ = forward.Close()
		}()
		body = forward
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, peerURL(p.Address, peerSyncApplyCreatePath), body)
	if err != nil || ctx.Err() != nil {
		http.Error(w, "review is no longer available", http.StatusConflict)
		return
	}
	req.ContentLength = r.ContentLength
	req.Header.Set(syncCreateTokenHeader, t.PeerToken)
	req.Header.Set("Expect", "100-continue")
	c, transport := d.clipboardPeerClient(t.Pin)
	c.Timeout = 35 * time.Second
	transport.ExpectContinueTimeout = time.Second
	defer transport.CloseIdleConnections()
	res, err := c.Do(req)
	if err != nil {
		http.Error(w, "create could not be confirmed; check the receiving device", http.StatusConflict)
		return
	}
	defer res.Body.Close()
	result, readErr := io.ReadAll(io.LimitReader(res.Body, localSyncCreateBodyLimit+1))
	var receipt struct {
		Created bool `json:"created"`
	}
	if res.StatusCode != http.StatusCreated || readErr != nil || len(result) > localSyncCreateBodyLimit ||
		!decodeLocalSyncCreateJSON(bytes.NewReader(result), &receipt) || !receipt.Created {
		http.Error(w, "create could not be confirmed; check the receiving device", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(receipt)
}

// The outbound HTTP transport must never own or close the server's request
// body. Gate reads and release the reference before the handler returns.
type localSyncCreateBody struct {
	mu     sync.Mutex
	reader io.Reader
}

func (b *localSyncCreateBody) Read(out []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.reader == nil {
		return 0, io.ErrClosedPipe
	}
	return b.reader.Read(out)
}

func (b *localSyncCreateBody) Close() error {
	b.mu.Lock()
	b.reader = nil
	b.mu.Unlock()
	return nil
}
