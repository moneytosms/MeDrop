package core

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/clipboard"
)

// Only a receiver that explicitly supports and requests PNG can redeem one.
// The cap is an opt-in hint, never an authorization. The existing TLS checks
// still bind redemption to the exact paired device.
const clipboardPNGHint = "X-DeviceShare-Clipboard-PNG-Limit"

var clipboardPNGSlots = make(chan struct{}, 2)

func clipboardPNGCap(c ClipboardSettings) int {
	if c.MaxPayloadBytes < 1 || c.MaxPayloadBytes > clipboard.MaxPNGBytes {
		return defaultClipboardPayload
	}
	return c.MaxPayloadBytes
}

func pngWireLimit(raw int) int {
	return base64.StdEncoding.EncodedLen(raw) + 1024
}

func requestedPNGCap(r *http.Request) int {
	h := r.Header.Values(clipboardPNGHint)
	if len(h) != 1 {
		return 0
	}
	n, err := strconv.Atoi(h[0])
	if err != nil || n < 1 || n > clipboard.MaxPNGBytes || strconv.Itoa(n) != h[0] {
		return 0
	}
	return n
}

func validPulledClipboard(reply clipboardReply, acceptPNG bool, capBytes int) bool {
	if reply.FileRef != nil {
		return false
	}
	if reply.Format != "png" {
		return len(reply.PNG) == 0 && reply.Width == 0 && reply.Height == 0 && reply.Metadata.Verify(reply.Text)
	}
	if !acceptPNG || reply.Text != "" {
		return false
	}
	select {
	case clipboardPNGSlots <- struct{}{}:
		defer func() { <-clipboardPNGSlots }()
	default:
		return false
	}
	meta := clipboard.PNGMetadata{Format: reply.Format, Size: reply.Size, Digest: reply.Digest, Width: reply.Width, Height: reply.Height}
	return clipboard.VerifyPNG(reply.PNG, meta, capBytes)
}

// Caller holds d.mu. Replacement and expiration never reach the OS clipboard.
func (d *daemon) armClipboardOfferLocked(o *clipboardOffer) {
	d.clearClipboardOffer()
	o.pendingGeneration = random()
	d.clipboardOffer = o
	o.timer = time.AfterFunc(time.Until(o.expires), func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.clipboardOffer == o {
			d.clearClipboardOffer()
		}
	})
}

func (d *daemon) controlClipboardPNGOffer(w http.ResponseWriter, r *http.Request) {
	select {
	case clipboardPNGSlots <- struct{}{}:
		defer func() { <-clipboardPNGSlots }()
	default:
		http.Error(w, "clipboard image processing is busy", http.StatusTooManyRequests)
		return
	}
	d.mu.Lock()
	capBytes := clipboardPNGCap(d.data.Config.Clipboard)
	d.mu.Unlock()
	var q struct {
		Peer              string `json:"peer"`
		TargetFingerprint string `json:"target_fingerprint"`
		PNG               []byte `json:"png"`
	}
	if !decodeClipboardRequestLimit(w, r, &q, pngWireLimit(capBytes)) {
		return
	}
	d.mu.Lock()
	p, ok := d.data.Peers[q.Peer]
	d.mu.Unlock()
	if !ok || !strings.EqualFold(q.TargetFingerprint, p.Fingerprint) || q.TargetFingerprint == "" {
		http.Error(w, "choose a paired device and its current fingerprint", http.StatusConflict)
		return
	}
	meta, err := clipboard.DescribePNG(q.PNG, capBytes)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.Context().Err() != nil {
		return
	}
	d.mu.Lock()
	current, ok := d.data.Peers[q.Peer]
	if !ok || current.Fingerprint != p.Fingerprint {
		d.mu.Unlock()
		http.Error(w, "peer not paired or identity changed", http.StatusConflict)
		return
	}
	if len(q.PNG) > clipboardPNGCap(d.data.Config.Clipboard) {
		d.mu.Unlock()
		http.Error(w, "clipboard image exceeds allowed size", http.StatusBadRequest)
		return
	}
	o := &clipboardOffer{id: rand.Text(), peer: p.Name, pin: p.Fingerprint, png: q.PNG,
		meta:  clipboard.Metadata{Format: meta.Format, Size: meta.Size, Digest: meta.Digest},
		width: meta.Width, height: meta.Height, expires: time.Now().Add(clipboardLease)}
	d.armClipboardOfferLocked(o)
	d.mu.Unlock()
	emit(w, struct {
		OfferID string    `json:"offer_id"`
		Expires time.Time `json:"expires"`
		clipboard.PNGMetadata
	}{o.id, o.expires, meta})
}
