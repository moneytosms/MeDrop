package core

import (
	"bytes"
	"context"
	"deviceshare/internal/clipboard"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const (
	peerPendingRichInspect  = "/peer/v1/clipboard/inspect-pending-rich"
	peerPendingRichAccept   = "/peer/v1/clipboard/accept-pending-rich"
	localPendingRichInspect = "/v1/clipboard/inspect-pending-rich"
	localPendingRichAccept  = "/v1/clipboard/accept-pending-rich"
	richMetadataLimit       = 4096
)

type richLocalSelection struct {
	Peer string `json:"peer"`
	Pin  string `json:"target_fingerprint"`
	clipboard.RichPendingRequest
}

func validRichRequest(q clipboard.RichPendingRequest, accept bool) bool {
	return validReceivingFingerprint(q.Generation) && (accept && q.Expected != nil && q.Expected.Valid(clipboard.MaxPNGBytes) || !accept && q.Expected == nil)
}
func (d *daemon) richOfferLocked(o *clipboardOffer, pin, generation string) (clipboard.RichPendingMeta, bool) {
	var m clipboard.RichPendingMeta
	// All automatic-source offers carry a nonzero auto generation. Rich
	// accepted offers remain manual, exact-format and must have no text.
	if o == nil || o.autoGeneration != 0 || o.pin != pin || d.data.Peers[o.peer].Fingerprint != pin || o.pendingGeneration != generation || !time.Now().Before(o.expires) || o.text != "" {
		return m, false
	}
	if peer := d.data.Peers[o.peer]; peer.Name != o.peer || !peer.allows("clipboard") {
		return m, false
	}
	m.Metadata = o.meta
	if o.meta.Format == "png" && len(o.png) == o.meta.Size && o.fileRef == nil {
		m.Width, m.Height = o.width, o.height
	} else if o.meta.Format == "file-ref" && o.fileRef != nil && len(o.png) == 0 {
		meta, ok := describeClipboardFileRef(*o.fileRef)
		if !ok || meta != o.meta {
			return m, false
		}
		m.Name, m.SizeBytes = o.fileRef.Name, o.fileRef.SizeBytes
	} else {
		return m, false
	}
	return m, m.Valid(clipboardPNGCap(d.data.Config.Clipboard))
}
func (d *daemon) receivePendingRich(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	unknown := clipboard.RichPendingResponse{State: "unknown"}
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
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		emit(w, unknown)
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, richMetadataLimit))
	var q clipboard.RichPendingRequest
	accept := r.URL.Path == peerPendingRichAccept
	if e != nil || !clipboard.DecodeRichPending(raw, &q) || !validRichRequest(q, accept) {
		emit(w, unknown)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	o := d.clipboardOffer
	m, ok := d.richOfferLocked(o, pin, q.Generation)
	out := unknown
	if ok && r.Context().Err() == nil {
		if !accept {
			out = clipboard.RichPendingResponse{State: "pending", Meta: &m}
		} else if *q.Expected == m {
			out = clipboard.RichPendingResponse{State: "accepted", Meta: &m, PNG: o.png}
			d.clearClipboardOffer()
		}
	}
	d.mu.Unlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	emit(w, out)
}
func validateRichResponse(out clipboard.RichPendingResponse, expected *clipboard.RichPendingMeta, capBytes int) bool {
	if out.Meta == nil || !out.Meta.Valid(capBytes) {
		return false
	}
	m := *out.Meta
	if m.Format == "file-ref" {
		meta, ok := describeClipboardFileRef(clipboardFileRef{Name: m.Name, SizeBytes: m.SizeBytes})
		if !ok || meta != m.Metadata {
			return false
		}
	}
	if expected == nil {
		return out.State == "pending" && len(out.PNG) == 0
	}
	if out.State != "accepted" || m != *expected {
		return false
	}
	if m.Format == "file-ref" {
		return len(out.PNG) == 0
	}
	select {
	case clipboardPNGSlots <- struct{}{}:
		defer func() { <-clipboardPNGSlots }()
	default:
		return false
	}
	return clipboard.VerifyPNG(out.PNG, m.PNGMeta(), capBytes)
}
func (d *daemon) controlPendingRich(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	unknown := clipboard.RichPendingResponse{State: "unknown"}
	ctl := http.NewResponseController(w)
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.ForceQuery || ctl.SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		http.Error(w, "invalid clipboard request", 400)
		return
	}
	raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, richMetadataLimit))
	var q richLocalSelection
	accept := r.URL.Path == localPendingRichAccept
	if e != nil || !clipboard.DecodeRichPending(raw, &q) || !validRichRequest(q.RichPendingRequest, accept) || validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Pin) {
		http.Error(w, "invalid clipboard request", 400)
		return
	}
	selection := localClipboardPendingSelection{name: q.Peer, pin: q.Pin, generation: q.Generation}
	d.mu.Lock()
	p, paired := d.clipboardPendingPeerLocked(selection)
	capBytes := clipboardPNGCap(d.data.Config.Clipboard)
	d.mu.Unlock()
	if !paired || accept && !q.Expected.Valid(capBytes) {
		emit(w, unknown)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	path := peerPendingRichInspect
	if accept {
		path = peerPendingRichAccept
	}
	wire, _ := json.Marshal(q.RichPendingRequest)
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, path), bytes.NewReader(wire))
	if e != nil {
		emit(w, unknown)
		return
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	c, tr := d.clipboardPeerClient(p.Fingerprint)
	defer tr.CloseIdleConnections()
	resp, e := c.Do(req)
	if e != nil {
		emit(w, unknown)
		return
	}
	defer resp.Body.Close()
	limit := richMetadataLimit
	if accept && q.Expected.Format == "png" {
		limit = pngWireLimit(capBytes) + richMetadataLimit
	}
	data, e := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	var out clipboard.RichPendingResponse
	if resp.StatusCode != 200 || e != nil || len(data) > limit || !clipboard.DecodeRichPending(data, &out) || !validateRichResponse(out, q.Expected, capBytes) || ctl.SetWriteDeadline(time.Now().Add(3*time.Second)) != nil {
		emit(w, unknown)
		return
	}
	// Recheck the exact paired recipient and current cap immediately before disclosure.
	var buf bytes.Buffer
	if json.NewEncoder(&buf).Encode(out) != nil {
		emit(w, unknown)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	live, paired := d.clipboardPendingPeerLocked(selection)
	if !paired || live.Address != p.Address || !out.Meta.Valid(clipboardPNGCap(d.data.Config.Clipboard)) || ctx.Err() != nil {
		emit(w, unknown)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, e = w.Write(buf.Bytes()); e == nil {
		_ = ctl.Flush()
	}
}
