package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

const (
	peerSyncPrepareCreatePath = "/peer/v1/sync/prepare-create"
	peerSyncApplyCreatePath   = "/peer/v1/sync/apply-create"
	syncCreateTokenHeader     = "X-Sync-Create-Token"
	syncCreateMaxBytes        = 16 << 20
	guardedCreateActiveLimit  = 16
	guardedCreateTTL          = 120 * time.Second
	guardedCreateReadTimeout  = 30 * time.Second
)

var errGuardedCreatePublicationUnknown = errors.New("publication outcome not confirmed")
var errGuardedCreateUnsupported = errors.New("reviewed create unavailable on this filesystem or staging domain")

type syncCreateSelection struct {
	Grant    string `json:"grant"`
	Revision string `json:"grant_revision"`
	Name     string `json:"relative_path"`
	Size     int64  `json:"size_bytes"`
	SHA256   string `json:"sha256"`
}
type syncCreateReceipt struct {
	syncCreateSelection
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}
type syncCreateRecord struct {
	syncCreateSelection
	pin      string
	resultID string
	grant    SyncGrant
	dir      *os.File
	expires  time.Time
	timer    *time.Timer
}
type syncCreateRecords struct {
	mu      sync.Mutex
	pending map[string]*syncCreateRecord
	active  int // Includes uploads that already consumed their token.
	closed  bool
}

func (s *syncCreateRecords) add(q *syncCreateRecord) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.active >= guardedCreateActiveLimit {
		return "", false
	}
	if s.pending == nil {
		s.pending = make(map[string]*syncCreateRecord)
	}
	token := random()
	for s.pending[token] != nil {
		token = random()
	}
	s.pending[token] = q
	s.active++
	q.timer = time.AfterFunc(time.Until(q.expires), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.pending[token] == q {
			delete(s.pending, token)
			s.active--
			_ = q.dir.Close()
		}
	})
	return token, true
}

func (s *syncCreateRecords) take(token, pin string, now time.Time) *syncCreateRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := s.pending[token]
	if q == nil || q.pin != pin || !now.Before(q.expires) {
		return nil
	}
	delete(s.pending, token)
	q.timer.Stop()
	return q
}

func (s *syncCreateRecords) done(q *syncCreateRecord) {
	_ = q.dir.Close()
	s.mu.Lock()
	s.active--
	s.mu.Unlock()
}

func (s *syncCreateRecords) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for token, q := range s.pending {
		delete(s.pending, token)
		q.timer.Stop()
		_ = q.dir.Close()
		s.active--
	}
}

func parseSyncCreateSelection(body io.Reader) (syncCreateSelection, bool) {
	var q syncCreateSelection
	d := json.NewDecoder(body)
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return q, false
	}
	seen := map[string]bool{}
	var size *int64
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return q, false
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return q, false
		}
		seen[key] = true
		var field any
		switch key {
		case "grant":
			field = &q.Grant
		case "grant_revision":
			field = &q.Revision
		case "relative_path":
			field = &q.Name
		case "size_bytes":
			field = &size
		case "sha256":
			field = &q.SHA256
		default:
			return q, false
		}
		if d.Decode(field) != nil {
			return q, false
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF || size == nil ||
		*size < 0 || *size > syncCreateMaxBytes || !grantName.MatchString(q.Grant) ||
		!validReceivingFingerprint(q.Revision) || !validReceivingFingerprint(q.SHA256) || !reviewCreateBasename(q.Name) {
		return q, false
	}
	q.Size = *size
	return q, true
}

func (d *daemon) receiveGuardedSyncCreate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	method := http.MethodPost
	if r.URL.Path == peerSyncApplyCreatePath {
		method = http.MethodPut
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "query not allowed", http.StatusBadRequest)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !guardedCreateSupported {
		http.Error(w, "reviewed create unavailable on this platform", http.StatusNotImplemented)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	if method == http.MethodPost {
		d.prepareGuardedSyncCreate(w, r, pin)
	} else {
		d.applyGuardedSyncCreate(w, r, pin)
	}
}

// Caller holds d.mu. Compare pin against both the grant and the live peer.
func (d *daemon) reviewedCreateGrant(q syncCreateSelection, pin string) (SyncGrant, bool) {
	g, ok := d.data.Grants[q.Grant]
	p, paired := d.data.Peers[g.Peer]
	return g, ok && paired && g.Fingerprint == pin && p.Fingerprint == pin && g.Revision == q.Revision
}

func (d *daemon) guardedCreateRoot(g SyncGrant) (*os.File, error) {
	dst, err := localSyncRoot(g.Root)
	state := canonicalStateDir(d.dir)
	if err != nil || under(dst, state) || under(state, dst) {
		return nil, errors.New("destination unavailable")
	}
	dir, err := openGuardedCreateDir(dst)
	if err != nil {
		return nil, err
	}
	if err = d.validateGuardedCreateRoot(dir); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

func (d *daemon) prepareGuardedSyncCreate(w http.ResponseWriter, r *http.Request, pin string) {
	var resultID string
	if values := r.Header.Values(syncCreateResultRequestHeader); len(values) != 0 {
		if len(values) != 1 || values[0] != "1" {
			http.Error(w, "invalid create result opt-in", http.StatusBadRequest)
			return
		}
		resultID = random()[:32]
	}
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		http.Error(w, "bounded review unavailable", http.StatusServiceUnavailable)
		return
	}
	q, valid := parseSyncCreateSelection(http.MaxBytesReader(w, r.Body, 1024))
	if !valid {
		http.Error(w, "invalid create selection", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	g, ok := d.reviewedCreateGrant(q, pin)
	d.mu.Unlock()
	if !ok {
		http.Error(w, "grant unavailable or changed", http.StatusConflict)
		return
	}
	dir, err := d.guardedCreateRoot(g)
	if err != nil {
		if errors.Is(err, errGuardedCreateUnsupported) {
			http.Error(w, errGuardedCreateUnsupported.Error(), http.StatusNotImplemented)
		} else {
			http.Error(w, "destination unavailable", http.StatusConflict)
		}
		return
	}
	ownsDir := true
	defer func() {
		if ownsDir {
			_ = dir.Close()
		}
	}()
	if !guardedCreateAbsent(dir, q.Name) {
		http.Error(w, "destination absent state not confirmed", http.StatusConflict)
		return
	}
	d.mu.Lock()
	current, allowed := d.reviewedCreateGrant(q, pin)
	if !allowed || current != g || r.Context().Err() != nil {
		d.mu.Unlock()
		http.Error(w, "grant unavailable or changed", http.StatusConflict)
		return
	}
	record := &syncCreateRecord{syncCreateSelection: q, pin: pin, resultID: resultID, grant: g, dir: dir, expires: time.Now().UTC().Add(guardedCreateTTL)}
	token, ok := d.syncCreates.add(record)
	d.mu.Unlock()
	if !ok {
		http.Error(w, "reviewed create busy", http.StatusTooManyRequests)
		return
	}
	ownsDir = false
	if resultID != "" {
		w.Header().Set(syncCreateResultIDHeader, resultID)
	}
	emit(w, syncCreateReceipt{syncCreateSelection: q, Token: token, ExpiresAt: record.expires})
}

func (d *daemon) applyGuardedSyncCreate(w http.ResponseWriter, r *http.Request, pin string) {
	token := singleReviewHeader(r.Header, syncCreateTokenHeader)
	if !validReceivingFingerprint(token) {
		http.Error(w, "invalid create token", http.StatusBadRequest)
		return
	}
	record := d.syncCreates.take(token, pin, time.Now())
	if record == nil {
		http.Error(w, "reviewed create unavailable", http.StatusConflict)
		return
	}
	defer d.syncCreates.done(record)
	d.applyGuardedSyncCreateRecord(w, r, record, nil)
}

func (d *daemon) applyGuardedSyncCreateRecord(w http.ResponseWriter, r *http.Request, record *syncCreateRecord, success func()) bool {
	if r.ContentLength != record.Size || len(r.TransferEncoding) != 0 {
		http.Error(w, "reviewed size differs", http.StatusBadRequest)
		return false
	}
	d.mu.Lock()
	g, allowed := d.reviewedCreateGrant(record.syncCreateSelection, record.pin)
	d.mu.Unlock()
	if !allowed || g != record.grant || r.Context().Err() != nil {
		http.Error(w, "grant unavailable or changed", http.StatusConflict)
		return false
	}
	deadline := time.Now().Add(guardedCreateReadTimeout)
	if record.expires.Before(deadline) {
		deadline = record.expires
	}
	if http.NewResponseController(w).SetReadDeadline(deadline) != nil {
		http.Error(w, "bounded upload unavailable", http.StatusServiceUnavailable)
		return false
	}
	stage, err := d.stageGuardedCreate(record.dir)
	if err != nil {
		if errors.Is(err, errGuardedCreateUnsupported) {
			http.Error(w, errGuardedCreateUnsupported.Error(), http.StatusNotImplemented)
		} else {
			http.Error(w, "safe staging unavailable", http.StatusServiceUnavailable)
		}
		return false
	}
	defer stage.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(stage, digest), io.LimitReader(r.Body, record.Size))
	if err != nil || n != record.Size || hex.EncodeToString(digest.Sum(nil)) != record.SHA256 || stage.Sync() != nil {
		http.Error(w, "reviewed contents could not be verified", http.StatusUnprocessableEntity)
		return false
	}
	if err := d.publishGuardedSyncCreate(r.Context(), record, stage); err != nil {
		if errors.Is(err, errGuardedCreateUnsupported) {
			http.Error(w, errGuardedCreateUnsupported.Error(), http.StatusNotImplemented)
		} else if errors.Is(err, errGuardedCreatePublicationUnknown) {
			http.Error(w, "publication could not be confirmed", http.StatusInternalServerError)
		} else {
			http.Error(w, "reviewed create rejected", http.StatusConflict)
		}
		return false
	}
	if record.dir.Sync() != nil {
		// Link succeeded. Never remove the published file or assert a retry is safe.
		http.Error(w, "file created but persistence could not be confirmed", http.StatusInternalServerError)
		return false
	}
	d.recordSyncCreateResult(r.Context(), record)
	if success != nil {
		success()
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	emit(w, map[string]bool{"created": true})
	return true
}

func (d *daemon) publishGuardedSyncCreate(ctx context.Context, record *syncCreateRecord, stage *os.File) error {
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	g, ok := d.reviewedCreateGrant(record.syncCreateSelection, record.pin)
	if !ok || g != record.grant || ctx.Err() != nil || !time.Now().Before(record.expires) {
		return errors.New("review expired or changed")
	}
	current, err := d.guardedCreateRoot(g)
	if err != nil {
		return err
	}
	defer current.Close()
	before, e1 := record.dir.Stat()
	after, e2 := current.Stat()
	if e1 != nil || e2 != nil || !os.SameFile(before, after) || ctx.Err() != nil || !time.Now().Before(record.expires) {
		return errors.New("reviewed root changed")
	}
	// Publish from the actual verified descriptor, never a source path.
	// Existing regular files, symlinks, and any concurrently created name all win.
	if err := linkGuardedCreate(stage, record.dir, record.Name); err != nil {
		if errors.Is(err, os.ErrExist) || errors.Is(err, errGuardedCreateUnsupported) {
			return err
		}
		return errGuardedCreatePublicationUnknown
	}
	return nil
}
