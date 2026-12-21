package core

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"deviceshare/internal/clipboard"
)

const (
	peerClipboardPendingPath = "/peer/v1/clipboard/pending"
	peerClipboardDeclinePath = "/peer/v1/clipboard/decline"
)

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
	if decline {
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
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	d.mu.Lock()
	o := d.clipboardOffer
	if o != nil && o.pin == pin && d.data.Peers[o.peer].Fingerprint == pin &&
		validReceivingFingerprint(o.pendingGeneration) && time.Now().Before(o.expires) && r.Context().Err() == nil &&
		(len(o.png) == 0 || len(o.png) <= clipboardPNGCap(d.data.Config.Clipboard)) &&
		(o.fileRef == nil || o.meta.Size <= clipboardPNGCap(d.data.Config.Clipboard)) &&
		(o.autoGeneration == 0 || d.clipboardAutoPolicyAllowsLocked(clipboard.AutoTarget{Name: o.peer, Fingerprint: pin}, o.autoGeneration, len(o.text))) {
		if !decline {
			reply = clipboardPendingReply{State: "pending", Generation: o.pendingGeneration}
		} else if generation == o.pendingGeneration {
			d.clearClipboardOffer()
			reply.State = "declined"
		}
	}
	d.mu.Unlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(3 * time.Second))
	emit(w, reply)
}
