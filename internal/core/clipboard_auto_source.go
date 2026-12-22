package core

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const clipboardSourcePath = clipboardAutoPath + "/source"
const clipboardSourceLease = 30 * time.Second

// Explicit local application input is not an operating-system clipboard
// observation. The local operator authorizes one bounded read of an input
// source they control, not global clipboard collection. Callers cannot assert
// source-app metadata, and exclusions fail closed for an unattributed source.
// Every ticket is memory-only, one-use, and tied to current consent.
type clipboardSourceTicket struct {
	id         string
	target     clipboard.AutoTarget
	generation uint64
	deliver    bool
	expires    time.Time
}

type clipboardSourceRequest struct {
	Action, Peer, Fingerprint, Ticket, Text string
}

// Decode a bounded object with exact, unique keys. Never allow a caller to
// supply an alleged app identifier, sensitive flag or trust source.
func decodeClipboardSourceRequest(body io.Reader) (clipboardSourceRequest, bool) {
	var q clipboardSourceRequest
	b, err := io.ReadAll(body)
	if err != nil || !utf8.Valid(b) {
		return q, false
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	first, err := dec.Token()
	if err != nil || first != json.Delim('{') {
		return q, false
	}
	fields := map[string]*string{"action": &q.Action, "peer": &q.Peer, "fingerprint": &q.Fingerprint, "ticket": &q.Ticket, "text": &q.Text}
	seen := map[string]bool{}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		dst := fields[name]
		if err != nil || !ok || dst == nil || seen[name] {
			return q, false
		}
		var value *string
		if dec.Decode(&value) != nil || value == nil {
			return q, false
		}
		*dst, seen[name] = *value, true
	}
	end, err := dec.Token()
	if err != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF || !seen["action"] {
		return q, false
	}
	switch q.Action {
	case "prepare", "prepare-deliver":
		return q, len(seen) == 3 && seen["peer"] && seen["fingerprint"] && validConfigPeerName(q.Peer) == nil && validClipboardAutoPin(q.Fingerprint)
	case "offer":
		return q, len(seen) == 3 && seen["ticket"] && seen["text"] && validClipboardAutoPin(q.Ticket)
	case "discard":
		return q, len(seen) == 2 && seen["ticket"] && validClipboardAutoPin(q.Ticket)
	}
	return q, false
}

func (d *daemon) controlClipboardSource(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || http.NewResponseController(w).SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		http.Error(w, "invalid explicit source request", http.StatusBadRequest)
		return
	}
	q, valid := decodeClipboardSourceRequest(http.MaxBytesReader(w, r.Body, clipboardWireLimit))
	if !valid {
		http.Error(w, "invalid explicit source request", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	locked := true
	defer func() {
		if locked {
			d.mu.Unlock()
		}
	}()
	if r.Context().Err() != nil {
		return
	}
	now := time.Now()
	c := d.data.Config.Clipboard
	if q.Action == "prepare" || q.Action == "prepare-deliver" {
		target := clipboard.AutoTarget{Name: q.Peer, Fingerprint: q.Fingerprint}
		gen := d.autoGenerationLocked()
		if len(c.ExcludedApps) != 0 || !d.clipboardAutoPolicyAllowsLocked(target, gen, 1) {
			http.Error(w, "explicit source requires enabled clipboard policy, exact eligible target and no app exclusions", http.StatusConflict)
			return
		}
		if now.Before(d.clipboardSourceTicket.expires) || (d.clipboardOffer != nil && now.Before(d.clipboardOffer.expires)) {
			http.Error(w, "an explicit source or clipboard offer is already pending", http.StatusConflict)
			return
		}
		ticket := clipboardSourceTicket{id: random(), target: target, generation: gen, deliver: q.Action == "prepare-deliver", expires: now.Add(clipboardSourceLease)}
		d.clipboardSourceTicket = ticket
		emit(w, struct {
			State    string    `json:"state"`
			Ticket   string    `json:"ticket"`
			MaxBytes int       `json:"max_bytes"`
			Expires  time.Time `json:"expires"`
		}{"ready", ticket.id, min(c.MaxPayloadBytes, clipboard.MaxTextBytes), ticket.expires})
		return
	}
	ticket := d.clipboardSourceTicket
	if ticket.id != q.Ticket || !now.Before(ticket.expires) {
		http.Error(w, "explicit source ticket unavailable", http.StatusConflict)
		return
	}
	// Exactly one event is permitted; failures cannot be retried with this
	// ticket. Discard never cancels a different ticket or existing offer.
	d.clipboardSourceTicket = clipboardSourceTicket{}
	if q.Action == "discard" {
		emit(w, map[string]string{"state": "discarded"})
		return
	}
	if len(c.ExcludedApps) != 0 || !d.clipboardAutoPolicyAllowsLocked(ticket.target, ticket.generation, len(q.Text)) {
		http.Error(w, "explicit source policy or payload limit changed", http.StatusConflict)
		return
	}
	if d.clipboardOffer != nil && now.Before(d.clipboardOffer.expires) {
		http.Error(w, "a clipboard offer is already pending", http.StatusConflict)
		return
	}
	meta, err := clipboard.Describe("text", q.Text)
	if err != nil {
		http.Error(w, "invalid source text", http.StatusBadRequest)
		return
	}
	if clipboardHistorySensitive("text", q.Text) || !d.clipboardSourceGate.Admit(now,
		clipboard.AutoPolicy{Enabled: c.AutoSync, Paused: c.Paused, Target: ticket.target, MaxBytes: c.MaxPayloadBytes, ExcludedApps: c.ExcludedApps},
		ticket.target, clipboard.AutoSample{Text: q.Text}) {
		emit(w, map[string]string{"state": "skipped"})
		return
	}
	// Same locked policy generation, pin and bounded text already checked.
	// Never queue, retry, replace a live offer, or auto-write a remote clipboard.
	o := &clipboardOffer{id: rand.Text(), peer: ticket.target.Name, pin: ticket.target.Fingerprint,
		text: q.Text, meta: meta, expires: now.Add(clipboardLease), autoGeneration: ticket.generation, deliverSource: ticket.deliver}
	d.armClipboardOfferLocked(o)
	d.mu.Unlock()
	locked = false
	delivery := ""
	if ticket.deliver {
		delivery = "not_confirmed"
		if d.notifyClipboardSource(r.Context(), o) {
			delivery = "received"
		}
	}
	emit(w, struct {
		State        string    `json:"state"`
		OfferID      string    `json:"offer_id"`
		Expires      time.Time `json:"expires"`
		AutoDelivery string    `json:"auto_delivery,omitempty"`
	}{"offered", o.id, o.expires, delivery})
}
