package core

import (
	"context"
	"encoding/hex"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const syncCreateReviewPath = "/v1/sync/review-create"
const peerSyncCreateReviewPath = "/peer/v1/sync/review-create"
const syncCreateReviewStateHeader = "X-Sync-Create-Review"

type syncCreateReviewRequest struct {
	Peer       string `json:"peer"`
	Pin        string `json:"target_fingerprint"`
	Grant      string `json:"grant"`
	Source     string `json:"source"`
	Name       string `json:"relative_path"`
	SourceName string `json:"source_name,omitempty"`
}

// An observation only. No file contents are read and no write is authorized.
type syncCreateReview struct {
	Peer                  string    `json:"peer"`
	Pin                   string    `json:"target_fingerprint"`
	Grant                 string    `json:"grant"`
	Revision              string    `json:"grant_revision"`
	Name                  string    `json:"relative_path"`
	SourceName            string    `json:"source_name,omitempty"`
	Size                  int64     `json:"size_bytes"`
	Destination           string    `json:"destination_state"`
	SourceContentVerified bool      `json:"source_content_verified"`
	Observed              time.Time `json:"observed_at"`
}

func reviewCreateBasename(s string) bool {
	return utf8.ValidString(s) && safeName(s) && !strings.HasPrefix(s, ".")
}

func singleReviewHeader(h http.Header, k string) string {
	vals := h.Values(k)
	if len(vals) != 1 {
		return ""
	}
	return vals[0]
}

func (d *daemon) controlSyncCreateReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var q syncCreateReviewRequest
	if !decode(w, r, &q) {
		return
	}
	if validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Pin) ||
		!grantName.MatchString(q.Grant) || !reviewCreateBasename(q.Name) ||
		(q.SourceName != "" && (!reviewCreateBasename(q.SourceName) || q.SourceName == q.Name)) ||
		!filepath.IsAbs(q.Source) || len(q.Source) > 4096 || filepath.Clean(q.Source) != q.Source {
		http.Error(w, "invalid create review selection", http.StatusBadRequest)
		return
	}
	if !d.syncReviewMu.TryLock() {
		http.Error(w, "create review busy", http.StatusTooManyRequests)
		return
	}
	defer d.syncReviewMu.Unlock()
	d.mu.Lock()
	p, paired := d.data.Peers[q.Peer]
	d.mu.Unlock()
	if !paired || p.Fingerprint != q.Pin {
		http.Error(w, "selected recipient changed", http.StatusConflict)
		return
	}
	src, err := localSyncRoot(q.Source)
	state := canonicalStateDir(d.dir)
	if err != nil || under(src, state) || under(state, src) {
		http.Error(w, "source directory unavailable", http.StatusBadRequest)
		return
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		http.Error(w, "source directory unavailable", http.StatusBadRequest)
		return
	}
	defer root.Close()
	sourceName := q.Name
	if q.SourceName != "" {
		sourceName = q.SourceName
	}
	// Source selection is local-only; the peer sees only the destination name.
	st, err := root.Lstat(sourceName)
	if err != nil || !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > maxSyncSize {
		http.Error(w, "select a supported regular source file", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	out, err := http.NewRequestWithContext(ctx, http.MethodHead, peerURL(p.Address, peerSyncCreateReviewPath), nil)
	if err != nil {
		http.Error(w, "recipient review unavailable", http.StatusConflict)
		return
	}
	out.Header.Set("X-Sync-Grant", q.Grant)
	out.Header.Set("X-Sync-Path", hex.EncodeToString([]byte(q.Name)))
	c, transport := d.clipboardPeerClient(q.Pin)
	defer transport.CloseIdleConnections()
	res, err := c.Do(out)
	if err != nil {
		http.Error(w, "recipient review unavailable", http.StatusConflict)
		return
	}
	defer res.Body.Close()
	rev := singleReviewHeader(res.Header, "X-Sync-Revision")
	if res.StatusCode != http.StatusNoContent ||
		singleReviewHeader(res.Header, syncCreateReviewStateHeader) != "absent" ||
		!validReceivingFingerprint(rev) {
		http.Error(w, "could not confirm an absent destination under the grant", http.StatusConflict)
		return
	}
	after, err := root.Lstat(sourceName)
	d.mu.Lock()
	cur, paired := d.data.Peers[q.Peer]
	d.mu.Unlock()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(st, after) ||
		after.Size() != st.Size() || !after.ModTime().Equal(st.ModTime()) || !paired ||
		cur.Fingerprint != q.Pin || r.Context().Err() != nil {
		http.Error(w, "selection changed during review", http.StatusConflict)
		return
	}
	emit(w, syncCreateReview{
		Peer: q.Peer, Pin: q.Pin, Grant: q.Grant, Revision: rev, Name: q.Name, SourceName: q.SourceName, Size: st.Size(),
		Destination: "absent", SourceContentVerified: false, Observed: time.Now().UTC(),
	})
}

func (d *daemon) receiveSyncCreateReview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodHead {
		w.Header().Set("Allow", "HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	grant := singleReviewHeader(r.Header, "X-Sync-Grant")
	encoded := singleReviewHeader(r.Header, "X-Sync-Path")
	if !grantName.MatchString(grant) || len(encoded) > 480 {
		http.Error(w, "invalid create review selection", http.StatusBadRequest)
		return
	}
	b, err := hex.DecodeString(encoded)
	name := string(b)
	if err != nil || !reviewCreateBasename(name) {
		http.Error(w, "invalid create review selection", http.StatusBadRequest)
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
	d.mu.Lock()
	g, granted := d.data.Grants[grant]
	p, paired := d.data.Peers[g.Peer]
	d.mu.Unlock()
	if !granted || !paired || g.Fingerprint != pin || p.Fingerprint != pin || !validReceivingFingerprint(g.Revision) {
		http.Error(w, "grant unavailable", http.StatusForbidden)
		return
	}
	dst, err := localSyncRoot(g.Root)
	state := canonicalStateDir(d.dir)
	if err != nil || under(dst, state) || under(state, dst) {
		http.Error(w, "destination unavailable", http.StatusConflict)
		return
	}
	root, err := os.OpenRoot(dst)
	if err != nil {
		http.Error(w, "destination unavailable", http.StatusConflict)
		return
	}
	defer root.Close()
	if _, err := root.Lstat(name); !os.IsNotExist(err) {
		http.Error(w, "could not confirm an absent destination", http.StatusConflict)
		return
	}
	d.mu.Lock()
	latest, granted := d.data.Grants[grant]
	p, paired = d.data.Peers[g.Peer]
	d.mu.Unlock()
	if !granted || latest != g || !paired || p.Fingerprint != pin || r.Context().Err() != nil {
		http.Error(w, "grant changed", http.StatusConflict)
		return
	}
	w.Header().Set("X-Sync-Revision", g.Revision)
	w.Header().Set(syncCreateReviewStateHeader, "absent")
	w.WriteHeader(http.StatusNoContent)
}
