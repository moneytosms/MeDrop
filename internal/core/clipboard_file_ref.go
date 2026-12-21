package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

// This capability negotiates display metadata, not a path, file handle, or
// permission to read bytes from either peer's filesystem.
const clipboardFileRefHint = "X-DeviceShare-Clipboard-File-Ref"
const clipboardFileRefFormat = "file-ref"
const clipboardFileRefWireLimit = 2048

type clipboardFileRef struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
}

// Size and digest describe the canonical reference metadata, not file contents.
// Keep the native file sender separate from this metadata-only offer.
func describeClipboardFileRef(ref clipboardFileRef) (clipboard.Metadata, bool) {
	if !utf8.ValidString(ref.Name) || !safeName(ref.Name) || ref.SizeBytes < 0 {
		return clipboard.Metadata{}, false
	}
	body, err := json.Marshal(ref)
	if err != nil {
		return clipboard.Metadata{}, false
	}
	sum := sha256.Sum256(body)
	return clipboard.Metadata{Format: clipboardFileRefFormat, Size: len(body), Digest: hex.EncodeToString(sum[:])}, true
}

func validPulledFileRef(reply clipboardReply, allow bool, capBytes int) bool {
	if !allow || reply.FileRef == nil || reply.Text != "" || len(reply.PNG) != 0 || reply.Width != 0 || reply.Height != 0 {
		return false
	}
	meta, ok := describeClipboardFileRef(*reply.FileRef)
	return ok && meta == reply.Metadata && meta.Size <= capBytes
}

func requestedClipboardFileRefCap(r *http.Request) int {
	values := r.Header.Values(clipboardFileRefHint)
	if len(values) != 1 {
		return 0
	}
	n, err := strconv.Atoi(values[0])
	if err != nil || n < 1 || n > clipboardFileRefWireLimit || strconv.Itoa(n) != values[0] {
		return 0
	}
	return n
}

func (d *daemon) controlClipboardFileRefOffer(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Peer              string            `json:"peer"`
		TargetFingerprint string            `json:"target_fingerprint"`
		FileRef           *clipboardFileRef `json:"file_ref"`
	}
	if !decodeClipboardRequestLimit(w, r, &q, clipboardFileRefWireLimit) {
		return
	}
	if q.FileRef == nil {
		http.Error(w, "provide a file reference", http.StatusBadRequest)
		return
	}
	meta, valid := describeClipboardFileRef(*q.FileRef)
	if !valid {
		http.Error(w, "invalid clipboard file reference", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	p, ok := d.data.Peers[q.Peer]
	if !ok || q.TargetFingerprint == "" || !strings.EqualFold(q.TargetFingerprint, p.Fingerprint) {
		d.mu.Unlock()
		http.Error(w, "choose a paired device and its current fingerprint", http.StatusConflict)
		return
	}
	if r.Context().Err() != nil {
		d.mu.Unlock()
		return
	}
	if meta.Size > clipboardPNGCap(d.data.Config.Clipboard) {
		d.mu.Unlock()
		http.Error(w, "clipboard file reference exceeds allowed size", http.StatusBadRequest)
		return
	}
	o := &clipboardOffer{id: rand.Text(), peer: p.Name, pin: p.Fingerprint,
		fileRef: q.FileRef, meta: meta, expires: time.Now().Add(clipboardLease)}
	d.armClipboardOfferLocked(o)
	d.mu.Unlock()
	emit(w, struct {
		OfferID string    `json:"offer_id"`
		Expires time.Time `json:"expires"`
		clipboard.Metadata
	}{o.id, o.expires, meta})
}
