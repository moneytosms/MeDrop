package core

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"deviceshare/internal/clipboard"
)

const (
	peerClipboardPendingPath       = "/peer/v1/clipboard/pending"
	peerClipboardDeclinePath       = "/peer/v1/clipboard/decline"
	peerClipboardAcceptPendingPath = "/peer/v1/clipboard/accept-pending"
)

type clipboardAcceptedPendingReply struct {
	State string `json:"state"`
	Text  string `json:"text"`
	clipboard.Metadata
}

type clipboardPendingReply struct {
	State      string `json:"state"`
	Generation string `json:"generation,omitempty"`
}

func decodeClipboardPendingGeneration(body io.Reader) (string, bool) {
	dec := json.NewDecoder(body)
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return "", false
	}
	key, err := dec.Token()
	if err != nil || key != "generation" {
		return "", false
	}
	var generation string
	if dec.Decode(&generation) != nil || !validReceivingFingerprint(generation) {
		return "", false
	}
	end, err := dec.Token()
	return generation, err == nil && end == json.Delim('}') && dec.Decode(new(any)) == io.EOF
}

func (d *daemon) receiveClipboardPending(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reply := clipboardPendingReply{State: "unknown"}
	if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		emit(w, reply)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		emit(w, reply)
		return
	}
	var generation string
	decline := r.URL.Path == peerClipboardDeclinePath
	accept := r.URL.Path == peerClipboardAcceptPendingPath
	if decline || accept {
		if http.NewResponseController(w).SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
			emit(w, reply)
			return
		}
		var ok bool
		generation, ok = decodeClipboardPendingGeneration(http.MaxBytesReader(w, r.Body, 256))
		if !ok {
			emit(w, reply)
			return
		}
	} else if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
		emit(w, reply)
		return
	}
	var accepted *clipboardAcceptedPendingReply
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	o := d.clipboardOffer
	if o != nil && o.pin == pin && d.data.Peers[o.peer].Fingerprint == pin &&
		validReceivingFingerprint(o.pendingGeneration) && time.Now().Before(o.expires) && r.Context().Err() == nil &&
		(len(o.png) == 0 || len(o.png) <= clipboardPNGCap(d.data.Config.Clipboard)) &&
		(o.fileRef == nil || o.meta.Size <= clipboardPNGCap(d.data.Config.Clipboard)) &&
		(o.autoGeneration == 0 || d.clipboardAutoPolicyAllowsLocked(clipboard.AutoTarget{Name: o.peer, Fingerprint: pin}, o.autoGeneration, len(o.text))) {
		if !decline && !accept {
			reply = clipboardPendingReply{State: "pending", Generation: o.pendingGeneration}
		} else if generation == o.pendingGeneration {
			if decline {
				d.clearClipboardOffer()
				reply.State = "declined"
			} else if value, ok := acceptClipboardOfferText(o, clipboardPNGCap(d.data.Config.Clipboard)); ok && r.Context().Err() == nil && time.Now().Before(o.expires) {
				accepted = &value
				d.clearClipboardOffer()
			}
		}
	}
	d.mu.Unlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Second))
	if accepted != nil {
		emit(w, accepted)
		return
	}
	emit(w, reply)
}

// Caller holds d.mu. Never expose tickets, file references, image bytes or
// data whose explicit typed metadata failed validation. Older text-only
// offers have zero metadata and are safely promoted to typed literal text.
func acceptClipboardOfferText(offer *clipboardOffer, limit int) (clipboardAcceptedPendingReply, bool) {
	if len(offer.png) != 0 || offer.fileRef != nil || len(offer.text) > limit {
		return clipboardAcceptedPendingReply{}, false
	}
	format := offer.meta.Format
	if format == "" {
		if offer.meta != (clipboard.Metadata{}) {
			return clipboardAcceptedPendingReply{}, false
		}
		format = "text"
	}
	meta, err := clipboard.Describe(format, offer.text)
	if err != nil || offer.meta.Format != "" && meta != offer.meta {
		return clipboardAcceptedPendingReply{}, false
	}
	return clipboardAcceptedPendingReply{State: "accepted", Text: offer.text, Metadata: meta}, true
}
