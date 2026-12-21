package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
	"unicode/utf8"
)

const (
	localClipboardPendingPath        = "/v1/clipboard/pending"
	localClipboardDeclinePendingPath = "/v1/clipboard/decline-pending"
	localClipboardPendingLimit       = 512
)

type localClipboardPendingSelection struct {
	name       string
	pin        string
	generation string
}

func decodeLocalClipboardPendingSelection(r io.Reader, decline bool) (localClipboardPendingSelection, bool) {
	var q localClipboardPendingSelection
	body, err := io.ReadAll(r)
	if err != nil || !utf8.Valid(body) {
		return q, false
	}
	fields := map[string]*string{"peer": &q.name, "target_fingerprint": &q.pin}
	if decline {
		fields["generation"] = &q.generation
	}
	if !exactCreateResultFields(bytes.NewReader(body), fields) ||
		validConfigPeerName(q.name) != nil || !validReceivingFingerprint(q.pin) ||
		(decline && !validReceivingFingerprint(q.generation)) {
		return localClipboardPendingSelection{}, false
	}
	return q, true
}

// Parse and project the peer response; never forward error bodies, arbitrary
// fields, or a generation for an action that did not return a pending offer.
func decodeLocalClipboardPendingReply(body []byte, decline bool) clipboardPendingReply {
	unknown := clipboardPendingReply{State: "unknown"}
	if !utf8.Valid(body) {
		return unknown
	}
	var out clipboardPendingReply
	if decline {
		if exactCreateResultFields(bytes.NewReader(body), map[string]*string{"state": &out.State}) &&
			out.State == "declined" {
			return out
		}
		return unknown
	}
	if exactCreateResultFields(bytes.NewReader(body), map[string]*string{
		"state": &out.State, "generation": &out.Generation,
	}) && out.State == "pending" && validReceivingFingerprint(out.Generation) {
		return out
	}
	return unknown
}

// The caller holds d.mu. The generation is only useful with an exact local
// identity selection and the same live paired recipient.
func (d *daemon) clipboardPendingPeerLocked(q localClipboardPendingSelection) (Peer, bool) {
	p, found := d.data.Peers[q.name]
	return p, found && p.Name == q.name && p.Fingerprint == q.pin && p.allows("clipboard")
}

func (d *daemon) controlClipboardPending(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	controller := http.NewResponseController(w)
	if r.URL.RawQuery != "" || r.URL.ForceQuery ||
		controller.SetReadDeadline(time.Now().Add(3*time.Second)) != nil {
		http.Error(w, "invalid clipboard request", http.StatusBadRequest)
		return
	}
	decline := r.URL.Path == localClipboardDeclinePendingPath
	q, valid := decodeLocalClipboardPendingSelection(http.MaxBytesReader(w, r.Body, localClipboardPendingLimit), decline)
	if !valid {
		http.Error(w, "invalid clipboard request", http.StatusBadRequest)
		return
	}
	unknown := clipboardPendingReply{State: "unknown"}
	d.mu.Lock()
	p, paired := d.clipboardPendingPeerLocked(q)
	d.mu.Unlock()
	if !paired {
		emit(w, unknown)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	reply := d.requestPeerClipboardPending(ctx, p, q.generation, decline)
	if reply.State == "unknown" || controller.SetWriteDeadline(time.Now().Add(2*time.Second)) != nil {
		emit(w, unknown)
		return
	}
	// Use the same lock as peer and permissions updates for the final
	// disclosure. Bound the small response write while holding it.
	d.mu.Lock()
	defer d.mu.Unlock()
	live, paired := d.clipboardPendingPeerLocked(q)
	if !paired || live.Address != p.Address || ctx.Err() != nil {
		emit(w, unknown)
		return
	}
	emit(w, reply)
}

func (d *daemon) requestPeerClipboardPending(ctx context.Context, peer Peer, generation string, decline bool) clipboardPendingReply {
	unknown := clipboardPendingReply{State: "unknown"}
	path := peerClipboardPendingPath
	var body io.Reader
	if decline {
		path = peerClipboardDeclinePath
		wire, err := json.Marshal(struct {
			Generation string `json:"generation"`
		}{generation})
		if err != nil {
			return unknown
		}
		body = bytes.NewReader(wire)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(peer.Address, path), body)
	if err != nil || ctx.Err() != nil {
		return unknown
	}
	if decline {
		r.Header.Set("Content-Type", "application/json")
	}
	client, transport := d.clipboardPeerClient(peer.Fingerprint)
	defer transport.CloseIdleConnections()
	resp, err := client.Do(r)
	if err != nil {
		return unknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return unknown
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, localClipboardPendingLimit+1))
	if err != nil || len(raw) > localClipboardPendingLimit || ctx.Err() != nil {
		return unknown
	}
	return decodeLocalClipboardPendingReply(raw, decline)
}
