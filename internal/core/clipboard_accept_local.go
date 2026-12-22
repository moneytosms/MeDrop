package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const localClipboardAcceptPendingPath = "/v1/clipboard/accept-pending"

type localClipboardAcceptReply struct {
	State string `json:"state"`
	Text  string `json:"text"`
	clipboard.Metadata
}

func decodeLocalClipboardAcceptReply(body []byte, capBytes int) (localClipboardAcceptReply, bool) {
	var out localClipboardAcceptReply
	if !utf8.Valid(body) {
		return out, false
	}
	d := json.NewDecoder(bytes.NewReader(body))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return out, false
	}
	fields := map[string]any{
		"state": &out.State, "text": &out.Text, "format": &out.Format,
		"size": &out.Size, "digest": &out.Digest,
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		dst := fields[key]
		if err != nil || !ok || dst == nil || d.Decode(dst) != nil {
			return localClipboardAcceptReply{}, false
		}
		delete(fields, key)
	}
	end, err := d.Token()
	if len(fields) != 0 || err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF ||
		out.State != "accepted" || (out.Format != "text" && out.Format != "html" && out.Format != "url") ||
		len(out.Text) > capBytes || !out.Metadata.Verify(out.Text) {
		return localClipboardAcceptReply{}, false
	}
	return out, true
}

func (d *daemon) controlAcceptClipboardPending(w http.ResponseWriter, r *http.Request) {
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
	q, valid := decodeLocalClipboardPendingSelection(http.MaxBytesReader(w, r.Body, localClipboardPendingLimit), true)
	if !valid {
		http.Error(w, "invalid clipboard request", http.StatusBadRequest)
		return
	}
	unknown := clipboardPendingReply{State: "unknown"}
	d.mu.Lock()
	p, paired := d.clipboardPendingPeerLocked(q)
	initialCap := min(clipboardPNGCap(d.data.Config.Clipboard), clipboard.MaxTextBytes)
	d.mu.Unlock()
	if !paired {
		emit(w, unknown)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	reply, ok := d.requestPeerClipboardAcceptPending(ctx, p, q.generation, initialCap)
	if !ok {
		emit(w, unknown)
		return
	}

	// The recipient explicitly asked to receive literal text. Encode before
	// reacquiring the peer lock; do not admit it into history or touch the OS.
	var response bytes.Buffer
	if json.NewEncoder(&response).Encode(reply) != nil ||
		controller.SetWriteDeadline(time.Now().Add(2*time.Second)) != nil {
		emit(w, unknown)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	live, paired := d.clipboardPendingPeerLocked(q)
	if !paired || live.Address != p.Address || len(reply.Text) > clipboardPNGCap(d.data.Config.Clipboard) || ctx.Err() != nil {
		// A peer may already have consumed the offer. Unknown does not
		// claim it was preserved and must not be treated as a retry signal.
		emit(w, unknown)
		return
	}
	d.clipboardSourceGate.ObserveRemote(time.Now(), reply.Text)
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(response.Bytes()); err == nil {
		_ = controller.Flush()
	}
}

func (d *daemon) requestPeerClipboardAcceptPending(ctx context.Context, peer Peer, generation string, capBytes int) (localClipboardAcceptReply, bool) {
	wire, err := json.Marshal(struct {
		Generation string `json:"generation"`
	}{generation})
	if err != nil {
		return localClipboardAcceptReply{}, false
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost,
		peerURL(peer.Address, "/peer/v1/clipboard/accept-pending"), bytes.NewReader(wire))
	if err != nil || ctx.Err() != nil {
		return localClipboardAcceptReply{}, false
	}
	r.GetBody = nil // An exact accept is not an operation to replay.
	r.Header.Set("Content-Type", "application/json")
	client, transport := d.clipboardPeerClient(peer.Fingerprint)
	defer transport.CloseIdleConnections()
	resp, err := client.Do(r)
	if err != nil {
		return localClipboardAcceptReply{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return localClipboardAcceptReply{}, false
	}
	// Text can occupy six JSON bytes per UTF-8 byte (an escaped ASCII
	// control), plus a small bounded envelope. Never read a PNG wire size.
	limit := capBytes*6 + 1024
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil || len(raw) > limit || ctx.Err() != nil {
		return localClipboardAcceptReply{}, false
	}
	return decodeLocalClipboardAcceptReply(raw, capBytes)
}
