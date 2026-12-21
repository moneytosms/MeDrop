package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

const localSyncCreateResultPath = "/v1/sync/create-result"

type localSyncCreateResultQuery struct {
	Peer     string `json:"peer"`
	Pin      string `json:"target_fingerprint"`
	ResultID string `json:"result_id"`
}

// Lookup cannot replay a write. Any result other than a confirmed historical
// success is intentionally unknown, not evidence that a file was not created.
func (d *daemon) controlSyncCreateResult(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(5*time.Second)) != nil {
		http.Error(w, "bounded lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	var q localSyncCreateResultQuery
	if r.URL.RawQuery != "" || r.URL.ForceQuery ||
		!exactCreateResultFields(http.MaxBytesReader(w, r.Body, 1024), map[string]*string{
			"peer": &q.Peer, "target_fingerprint": &q.Pin, "result_id": &q.ResultID,
		}) ||
		validConfigPeerName(q.Peer) != nil || !validReceivingFingerprint(q.Pin) || !validSyncCreateResultID(q.ResultID) {
		http.Error(w, "invalid result lookup", http.StatusBadRequest)
		return
	}
	answer := d.lookupSyncCreateResult(r.Context(), q)
	emit(w, map[string]string{"state": answer})
}

func (d *daemon) lookupSyncCreateResult(ctx context.Context, q localSyncCreateResultQuery) string {
	const unknown = "unknown"
	const confirmed = "confirmed_created"
	sel := localSyncCreateSelection{Peer: q.Peer, Pin: q.Pin}
	p, current := d.pairedTargetForSyncCreate(sel)
	if !current || !d.reserveLocalSyncCreate(time.Now()) {
		return unknown
	}
	defer d.releaseLocalSyncCreate()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	body, err := json.Marshal(struct {
		ResultID string `json:"result_id"`
	}{q.ResultID})
	if err != nil {
		return unknown
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(p.Address, peerSyncCreateResultPath), bytes.NewReader(body))
	if err != nil {
		return unknown
	}
	req.Header.Set("Content-Type", "application/json")
	c, transport := d.clipboardPeerClient(q.Pin)
	defer transport.CloseIdleConnections()
	resp, err := c.Do(req)
	if err != nil {
		return unknown
	}
	defer resp.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	var state string
	if err != nil || resp.StatusCode != http.StatusOK || len(reply) > 1024 ||
		!exactCreateResultFields(bytes.NewReader(reply), map[string]*string{"state": &state}) || state != confirmed {
		return unknown
	}
	live, stillPaired := d.pairedTargetForSyncCreate(sel)
	if !stillPaired || live.Address != p.Address || ctx.Err() != nil {
		return unknown
	}
	return confirmed
}

// The receiver reply can only confirm success with one exact, unambiguous state
// field. Reject duplicate, unknown, omitted and case-variant fields.
func exactCreateResultFields(body io.Reader, fields map[string]*string) bool {
	d := json.NewDecoder(body)
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		dst := fields[key]
		if err != nil || !ok || dst == nil || seen[key] || d.Decode(dst) != nil {
			return false
		}
		seen[key] = true
	}
	end, err := d.Token()
	return len(seen) == len(fields) && err == nil && end == json.Delim('}') && d.Decode(new(any)) == io.EOF
}
