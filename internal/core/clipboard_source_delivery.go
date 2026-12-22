package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const (
	peerClipboardSourceNoticePath = "/peer/v1/clipboard/source-notice"
	peerClipboardSourceAcceptPath = "/peer/v1/clipboard/accept-source"
	clipboardSourceCapHeader      = "X-DeviceShare-Source-Text-Limit"
	clipboardSourceNoticeTimeout  = 2500 * time.Millisecond
)

type clipboardSourceNotice struct {
	Generation string `json:"generation"`
	clipboard.Metadata
}

// Strict, bounded wire objects. Reject unknown/duplicate fields, nulls and
// trailing values. Only the dedicated source protocol carries these markers;
// a marker from a peer is not proof of original OS clipboard provenance.
func decodeClipboardDeliveryFields(body []byte, fields map[string]any) bool {
	if !utf8.Valid(body) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		dst := fields[key]
		if err != nil || !ok || dst == nil {
			return false
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, dst) != nil {
			return false
		}
		delete(fields, key)
	}
	end, err := d.Token()
	return len(fields) == 0 && err == nil && end == json.Delim('}') && d.Decode(new(any)) == io.EOF
}
func decodeClipboardSourceNotice(body []byte) (clipboardSourceNotice, bool) {
	var q clipboardSourceNotice
	ok := decodeClipboardDeliveryFields(body, map[string]any{"generation": &q.Generation, "format": &q.Format, "size": &q.Size, "digest": &q.Digest})
	return q, ok && validClipboardAutoPin(q.Generation) && q.Format == "text" && q.Size > 0 && q.Size <= clipboard.MaxTextBytes && validClipboardAutoPin(q.Digest)
}
func (d *daemon) sourceDeliveryAllowedLocked(o *clipboardOffer) bool {
	return len(d.data.Config.Clipboard.ExcludedApps) == 0 && o != nil && o.deliverSource && o.meta.Format == "text" && validClipboardAutoPin(o.pendingGeneration) && time.Now().Before(o.expires) &&
		d.clipboardAutoPolicyAllowsLocked(clipboard.AutoTarget{Name: o.peer, Fingerprint: o.pin}, o.autoGeneration, len(o.text))
}

// The sender explicitly designated this single source event for automatic
// application-inbox delivery. The notice contains metadata, not text. It is
// best effort and synchronous/bounded; no retries or background workers.
// An ordinary offer-source or legacy manual offer never sends a notice.
func (d *daemon) notifyClipboardSource(ctx context.Context, o *clipboardOffer) bool {
	ctx, cancel := context.WithTimeout(ctx, clipboardSourceNoticeTimeout)
	defer cancel()
	d.mu.Lock()
	if d.clipboardOffer != o || !d.sourceDeliveryAllowedLocked(o) || ctx.Err() != nil {
		d.mu.Unlock()
		return false
	}
	p := d.data.Peers[o.peer]
	q := clipboardSourceNotice{Generation: o.pendingGeneration, Metadata: o.meta}
	d.mu.Unlock()
	wire, err := json.Marshal(q)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, peerClipboardSourceNoticePath), bytes.NewReader(wire))
	if err != nil {
		return false
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	client, tr := d.clipboardPeerClient(p.Fingerprint)
	defer tr.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 513))
	if err != nil || len(raw) > 512 || ctx.Err() != nil {
		return false
	}
	var state, gen string
	return decodeClipboardDeliveryFields(raw, map[string]any{"state": &state, "generation": &gen}) && state == "received" && gen == q.Generation
}

// Only an offer explicitly marked for automatic delivery can be consumed
// through this endpoint. No fallback to a manual/generic pending offer.
// Receiver's cap is explicit and checked before consuming. The point-in-time
// consent and exact peer pin must still hold when the response is committed.
func (d *daemon) receiveClipboardSourceAccept(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	unknown := clipboardPendingReply{State: "unknown"}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.ForceQuery || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		emit(w, unknown)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		emit(w, unknown)
		return
	}
	caps := r.Header.Values(clipboardSourceCapHeader)
	if len(caps) != 1 {
		emit(w, unknown)
		return
	}
	capBytes, err := strconv.Atoi(caps[0])
	if err != nil || capBytes < 1 || capBytes > clipboard.MaxTextBytes || strconv.Itoa(capBytes) != caps[0] || http.NewResponseController(w).SetReadDeadline(time.Now().Add(2*time.Second)) != nil {
		emit(w, unknown)
		return
	}
	gen, ok := decodeClipboardPendingGeneration(http.MaxBytesReader(w, r.Body, 256))
	if !ok {
		emit(w, unknown)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	o := d.clipboardOffer
	if !d.sourceDeliveryAllowedLocked(o) || o.pin != pin || o.pendingGeneration != gen || r.Context().Err() != nil {
		d.mu.Unlock()
		emit(w, unknown)
		return
	}
	accepted, ok := acceptClipboardOfferText(o, min(capBytes, clipboardPNGCap(d.data.Config.Clipboard)))
	if !ok || accepted.Format != "text" {
		d.mu.Unlock()
		emit(w, unknown)
		return
	}
	d.clearClipboardOffer()
	d.mu.Unlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Second))
	emit(w, accepted)
}

func (d *daemon) requestClipboardSourceAccept(ctx context.Context, p Peer, gen string, capBytes int) (localClipboardAcceptReply, bool) {
	wire, err := json.Marshal(map[string]string{"generation": gen})
	if err != nil {
		return localClipboardAcceptReply{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, peerClipboardSourceAcceptPath), bytes.NewReader(wire))
	if err != nil || ctx.Err() != nil {
		return localClipboardAcceptReply{}, false
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(clipboardSourceCapHeader, strconv.Itoa(capBytes))
	client, tr := d.clipboardPeerClient(p.Fingerprint)
	defer tr.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return localClipboardAcceptReply{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return localClipboardAcceptReply{}, false
	}
	limit := capBytes*6 + 1024
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(raw) > limit || ctx.Err() != nil {
		return localClipboardAcceptReply{}, false
	}
	return decodeLocalClipboardAcceptReply(raw, capBytes)
}

// Bilateral consent: process only a current source notice from the one
// explicitly selected incoming pin. No payload is requested before this
// check, and a paused/revoked/replaced session cannot commit the response.
// A live offer consumed during concurrent revocation cannot be rolled back.
func (d *daemon) receiveClipboardSourceNotice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	unknown := clipboardPendingReply{State: "not_received"}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.ForceQuery || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		emit(w, unknown)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		emit(w, unknown)
		return
	}
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(2*time.Second)) != nil {
		emit(w, unknown)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil {
		emit(w, unknown)
		return
	}
	q, ok := decodeClipboardSourceNotice(raw)
	if !ok {
		emit(w, unknown)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	d.mu.Lock()
	s := &d.clipboardSourceReceive
	c := d.data.Config.Clipboard
	d.invalidateClipboardSourceReceiveLocked(c, c)
	now := time.Now()
	capBytes := min(c.MaxPayloadBytes, clipboard.MaxTextBytes)
	if s.id == "" || s.pin != pin || s.busy != "" || len(c.ExcludedApps) != 0 || !d.clipboardAutoEligible(s.peer, pin) || q.Size > capBytes || (!s.lastAttempt.IsZero() && now.Sub(s.lastAttempt) < clipboardSourceReceiveCooldown) || ctx.Err() != nil {
		d.mu.Unlock()
		emit(w, unknown)
		return
	}
	for _, seen := range s.seen {
		if seen == q.Generation {
			d.mu.Unlock()
			emit(w, unknown)
			return
		}
	}
	s.seen[s.next] = q.Generation
	s.next = (s.next + 1) % len(s.seen)
	s.busy = q.Generation
	s.cancel = cancel
	s.lastAttempt = now
	peer := d.data.Peers[s.peer]
	session := s.id
	d.mu.Unlock()
	reply, ok := d.requestClipboardSourceAccept(ctx, peer, q.Generation, capBytes)
	d.mu.Lock()
	defer d.mu.Unlock()
	s = &d.clipboardSourceReceive
	c = d.data.Config.Clipboard
	if s.id != session || s.busy != q.Generation {
		emit(w, unknown)
		return
	}
	s.busy = ""
	s.cancel = nil
	live := d.data.Peers[s.peer]
	if !ok || ctx.Err() != nil || !d.clipboardAutoEligible(s.peer, pin) || live.Address != peer.Address || len(c.ExcludedApps) != 0 || reply.Metadata != q.Metadata || reply.Format != "text" || len(reply.Text) > min(c.MaxPayloadBytes, clipboard.MaxTextBytes) || clipboardHistorySensitive("text", reply.Text) || reply.Digest == s.lastDigest {
		emit(w, unknown)
		return
	}
	now = time.Now()
	d.clearClipboardSourceReceivedLocked()
	slot := &clipboardSourceReceived{Generation: q.Generation, Received: now.UTC(), Expires: now.Add(clipboardLease), Metadata: reply.Metadata, text: reply.Text}
	s.slot = slot
	s.lastDigest = reply.Digest
	slot.timer = time.AfterFunc(time.Until(slot.Expires), func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.clipboardSourceReceive.slot == slot {
			d.clearClipboardSourceReceivedLocked()
		}
	})
	d.clipboardSourceGate.ObserveRemote(now, reply.Text)
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Second))
	emit(w, clipboardPendingReply{State: "received", Generation: q.Generation})
}
