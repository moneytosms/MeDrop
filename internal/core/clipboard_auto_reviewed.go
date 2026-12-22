package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"
	"unicode/utf8"
)

const clipboardAutoReviewedPath = clipboardAutoPath + "/reviewed"

// The review revision identifies the exact current automatic policy and is
// independent of the durable configuration or a caller's authority. It is
// invalidated by policy changes, permission loss for the selected peer, and
// restart. Never treat it as a bearer token or a source-app assertion.
// Caller holds d.mu.
func (d *daemon) clipboardAutoStatusLocked() clipboardAutoStatus {
	if d.clipboardReviewRevision == "" {
		d.clipboardReviewRevision = random()
	}
	c := d.data.Config.Clipboard
	return clipboardAutoStatus{
		Enabled: c.AutoSync, Paused: c.Paused, Peer: c.AutoTargetPeer, Fingerprint: c.AutoTargetFingerprint,
		Eligible: d.clipboardAutoEligible(c.AutoTargetPeer, c.AutoTargetFingerprint), Runtime: "not_implemented",
		RuntimeReason: "source_provenance_unavailable", ExplicitSource: true, ExplicitSourceExcluded: len(c.ExcludedApps) > 0,
		ReviewRevision: d.clipboardReviewRevision,
	}
}

type reviewedClipboardAutoRequest struct{ action, peer, pin, revision string }

// Reject missing, extra, duplicate and null fields. A stale reviewed update
// must never be interpreted as an older unguarded policy action.
func decodeReviewedClipboardAutoRequest(body io.Reader) (reviewedClipboardAutoRequest, bool) {
	var q reviewedClipboardAutoRequest
	b, err := io.ReadAll(body)
	if err != nil || !utf8.Valid(b) {
		return q, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return q, false
	}
	fields := map[string]*string{"action": &q.action, "peer": &q.peer, "fingerprint": &q.pin, "review_revision": &q.revision}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		dst := fields[name]
		if err != nil || !ok || dst == nil {
			return q, false
		}
		var value *string
		if d.Decode(&value) != nil || value == nil {
			return q, false
		}
		*dst = *value
		delete(fields, name)
	}
	end, err := d.Token()
	return q, len(fields) == 0 && err == nil && end == json.Delim('}') && d.Decode(new(any)) == io.EOF &&
		(q.action == "enable-target" || q.action == "pause-target") && validConfigPeerName(q.peer) == nil && validClipboardAutoPin(q.pin) && validClipboardAutoPin(q.revision)
}

// Performs one explicitly reviewed transition under the same lock which
// guards the automatic offer and trust state. Never briefly enable an old
// target while updating the chosen target. Do not touch any other config.
func (d *daemon) controlClipboardAutoReviewed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || http.NewResponseController(w).SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		http.Error(w, "invalid reviewed policy request", 400)
		return
	}
	q, ok := decodeReviewedClipboardAutoRequest(http.MaxBytesReader(w, r.Body, 2048))
	if !ok {
		http.Error(w, "invalid reviewed policy request", 400)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	status := d.clipboardAutoStatusLocked()
	if q.revision != status.ReviewRevision {
		http.Error(w, "clipboard policy changed; review again", 409)
		return
	}
	prior := d.data.Config.Clipboard
	next := prior
	switch q.action {
	case "enable-target":
		if !d.clipboardAutoEligible(q.peer, q.pin) || len(prior.ExcludedApps) != 0 {
			http.Error(w, "explicit source target unavailable or app exclusions active", 409)
			return
		}
		next.AutoTargetPeer, next.AutoTargetFingerprint = q.peer, q.pin
		next.AutoSync, next.Paused = true, false
	case "pause-target":
		if prior.AutoTargetPeer != q.peer || prior.AutoTargetFingerprint != q.pin {
			http.Error(w, "review the current saved target", 409)
			return
		}
		next.Paused = true
	}
	if prior.AutoSync != next.AutoSync || prior.Paused != next.Paused || prior.AutoTargetPeer != next.AutoTargetPeer || prior.AutoTargetFingerprint != next.AutoTargetFingerprint {
		d.data.Config.Clipboard = next
		if err := d.save(); err != nil {
			d.data.Config.Clipboard = prior
			http.Error(w, "could not save clipboard policy", 500)
			return
		}
	}
	d.invalidateClipboardAutoLocked(prior)
	emit(w, d.clipboardAutoStatusLocked())
}
