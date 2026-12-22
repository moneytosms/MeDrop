package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const clipboardSourceReceivePath = clipboardAutoPath + "/receive-source"
const clipboardSourceReceiveCooldown = 500 * time.Millisecond

// Separate recipient authorization for one pinned peer and text only. The
// slot, consent and recent generations are never persisted, never a global
// source assertion, and never justify an OS clipboard read or write.
// All access is under d.mu.
type clipboardSourceReceive struct {
	id, peer, pin string
	busy          string
	cancel        context.CancelFunc
	lastAttempt   time.Time
	seen          [128]string
	next          int
	lastDigest    string
	slot          *clipboardSourceReceived
}
type clipboardSourceReceived struct {
	Generation string    `json:"generation"`
	Received   time.Time `json:"received"`
	Expires    time.Time `json:"expires"`
	clipboard.Metadata
	text  string
	timer *time.Timer
}
type clipboardSourceReceiveStatus struct {
	Enabled     bool                     `json:"enabled"`
	Peer        string                   `json:"peer,omitempty"`
	Fingerprint string                   `json:"fingerprint,omitempty"`
	Format      string                   `json:"format,omitempty"`
	Runtime     string                   `json:"runtime"`
	Current     *clipboardSourceReceived `json:"current,omitempty"`
}
type clipboardSourceReceiveRequest struct{ Action, Peer, Fingerprint, Format, Generation string }

// All fields must be unique, strings, and exactly those permitted per action.
func decodeClipboardSourceReceiveRequest(body io.Reader) (clipboardSourceReceiveRequest, bool) {
	var q clipboardSourceReceiveRequest
	b, err := io.ReadAll(body)
	if err != nil || !utf8.Valid(b) {
		return q, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return q, false
	}
	fields := map[string]*string{"action": &q.Action, "peer": &q.Peer, "fingerprint": &q.Fingerprint, "format": &q.Format, "generation": &q.Generation}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		dst := fields[key]
		if err != nil || !ok || dst == nil || seen[key] {
			return q, false
		}
		var value *string
		if dec.Decode(&value) != nil || value == nil {
			return q, false
		}
		*dst, seen[key] = *value, true
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF || !seen["action"] {
		return q, false
	}
	switch q.Action {
	case "status":
		return q, len(seen) == 1
	case "enable":
		return q, len(seen) == 4 && seen["peer"] && seen["fingerprint"] && seen["format"] && q.Format == "text" && validConfigPeerName(q.Peer) == nil && validClipboardAutoPin(q.Fingerprint)
	case "pause":
		return q, len(seen) == 3 && seen["peer"] && seen["fingerprint"] && validConfigPeerName(q.Peer) == nil && validClipboardAutoPin(q.Fingerprint)
	case "read", "clear":
		return q, len(seen) == 2 && seen["generation"] && validClipboardAutoPin(q.Generation)
	}
	return q, false
}
func (d *daemon) clearClipboardSourceReceivedLocked() {
	if s := d.clipboardSourceReceive.slot; s != nil {
		if s.timer != nil {
			s.timer.Stop()
		}
		d.clipboardSourceReceive.slot = nil
	}
}
func (d *daemon) resetClipboardSourceReceiveLocked() {
	if cancel := d.clipboardSourceReceive.cancel; cancel != nil {
		cancel()
	}
	d.clearClipboardSourceReceivedLocked()
	d.clipboardSourceReceive = clipboardSourceReceive{}
}

// Revocation/permission removal and source restrictions end the session in
// memory. Changing outgoing targets is independent of this inbound consent.
func (d *daemon) invalidateClipboardSourceReceiveLocked(before, next ClipboardSettings) {
	s := &d.clipboardSourceReceive
	if s.id != "" && (!d.clipboardAutoEligible(s.peer, s.pin) || before.MaxPayloadBytes != next.MaxPayloadBytes || !slices.Equal(before.ExcludedApps, next.ExcludedApps) || len(next.ExcludedApps) != 0) {
		d.resetClipboardSourceReceiveLocked()
	}
}
func (d *daemon) sourceReceiveStatusLocked() clipboardSourceReceiveStatus {
	s := &d.clipboardSourceReceive
	if s.slot != nil && !time.Now().Before(s.slot.Expires) {
		d.clearClipboardSourceReceivedLocked()
	}
	out := clipboardSourceReceiveStatus{Enabled: s.id != "", Peer: s.peer, Fingerprint: s.pin, Runtime: "volatile_application_inbox"}
	if out.Enabled {
		out.Format = "text"
	}
	if s.slot != nil {
		out.Current = &clipboardSourceReceived{Generation: s.slot.Generation, Received: s.slot.Received, Expires: s.slot.Expires, Metadata: s.slot.Metadata}
	}
	return out
}
func (d *daemon) controlClipboardSourceReceive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || http.NewResponseController(w).SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		http.Error(w, "invalid source receive request", 400)
		return
	}
	q, ok := decodeClipboardSourceReceiveRequest(http.MaxBytesReader(w, r.Body, 2048))
	if !ok {
		http.Error(w, "invalid source receive request", 400)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Context().Err() != nil {
		return
	}
	s := &d.clipboardSourceReceive
	c := d.data.Config.Clipboard
	d.invalidateClipboardSourceReceiveLocked(c, c)
	switch q.Action {
	case "enable":
		if !d.clipboardAutoEligible(q.Peer, q.Fingerprint) || len(c.ExcludedApps) != 0 {
			http.Error(w, "source receive target unavailable or app exclusions active", 409)
			return
		}
		if s.id != "" && (s.peer != q.Peer || s.pin != q.Fingerprint) {
			http.Error(w, "pause the existing source receive session first", 409)
			return
		}
		if s.id == "" {
			s.id, s.peer, s.pin = random(), q.Peer, q.Fingerprint
		}
	case "pause":
		if s.id == "" || s.peer != q.Peer || s.pin != q.Fingerprint {
			http.Error(w, "source receive session changed", 409)
			return
		}
		d.resetClipboardSourceReceiveLocked()
	case "read", "clear":
		slot := s.slot
		if s.id == "" || slot == nil || slot.Generation != q.Generation || !time.Now().Before(slot.Expires) {
			http.Error(w, "source inbox item unavailable or changed", 409)
			return
		}
		if q.Action == "read" {
			d.clipboardSourceGate.ObserveRemote(time.Now(), slot.text)
			emit(w, struct {
				State      string    `json:"state"`
				Generation string    `json:"generation"`
				Text       string    `json:"text"`
				Expires    time.Time `json:"expires"`
				clipboard.Metadata
			}{"received", slot.Generation, slot.text, slot.Expires, slot.Metadata})
			return
		}
		d.clearClipboardSourceReceivedLocked()
	}
	emit(w, d.sourceReceiveStatusLocked())
}
