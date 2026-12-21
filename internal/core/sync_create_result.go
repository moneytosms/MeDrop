package core

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	peerSyncCreateResultPath      = "/peer/v1/sync/create-result"
	syncCreateResultRequestHeader = "X-Sync-Create-Result"
	syncCreateResultIDHeader      = "X-Sync-Create-Result-ID"
	syncCreateResultTimeout       = 2 * time.Second
)

func validSyncCreateResultID(id string) bool {
	if len(id) != 32 || id != strings.ToLower(id) {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func decodeSyncCreateResultID(body io.Reader) (string, bool) {
	dec := json.NewDecoder(body)
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return "", false
	}
	key, err := dec.Token()
	if err != nil || key != "result_id" {
		return "", false
	}
	var id string
	if dec.Decode(&id) != nil || !validSyncCreateResultID(id) {
		return "", false
	}
	end, err := dec.Token()
	return id, err == nil && end == json.Delim('}') && dec.Decode(new(any)) == io.EOF
}

// Record a historical success only after link and directory fsync. Request
// cancellation cannot undo publication, so make one bounded durable write
// independently of the disconnected client. A missing row proves nothing.
func (d *daemon) recordSyncCreateResult(ctx context.Context, record *syncCreateRecord) {
	if record.resultID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), syncCreateResultTimeout)
	defer cancel()
	now := time.Now()
	if !d.mu.TryLock() {
		return
	}
	defer d.mu.Unlock()
	g, allowed := d.reviewedCreateGrant(record.syncCreateSelection, record.pin)
	if !allowed || g != record.grant || ctx.Err() != nil || !d.storeMu.TryLock() {
		return
	}
	store := d.store
	d.storeMu.Unlock()
	if store != nil {
		_ = store.insertSyncCreateResult(ctx, record.resultID, record.pin, record.Revision, now)
	}
}

func (d *daemon) receiveSyncCreateResult(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "invalid result lookup", http.StatusBadRequest)
		return
	}
	if r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	if http.NewResponseController(w).SetReadDeadline(time.Now().Add(syncCreateResultTimeout)) != nil {
		http.Error(w, "bounded result lookup unavailable", http.StatusServiceUnavailable)
		return
	}
	id, ok := decodeSyncCreateResultID(http.MaxBytesReader(w, r.Body, 256))
	if !ok {
		http.Error(w, "invalid result lookup", http.StatusBadRequest)
		return
	}
	pin := fingerprint(r.TLS.PeerCertificates[0].Raw)
	ctx, cancel := context.WithTimeout(r.Context(), syncCreateResultTimeout)
	defer cancel()
	state := "unknown"
	if d.syncCreateResultConfirmed(ctx, id, pin) {
		state = "confirmed_created"
	}
	emit(w, map[string]string{"state": state})
}

func (d *daemon) syncCreateResultConfirmed(ctx context.Context, id, pin string) bool {
	if !d.storeMu.TryLock() {
		return false
	}
	store := d.store
	d.storeMu.Unlock()
	if store == nil {
		return false
	}
	revision, err := store.lookupSyncCreateResult(ctx, id, pin, time.Now())
	if err != nil || !validReceivingFingerprint(revision) || ctx.Err() != nil {
		return false
	}
	if !d.mu.TryLock() {
		return false
	}
	defer d.mu.Unlock()
	for _, g := range d.data.Grants {
		if g.Revision == revision && g.Fingerprint == pin {
			p, paired := d.data.Peers[g.Peer]
			return paired && p.Fingerprint == pin
		}
	}
	return false
}
