package bindings

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

var (
	errClipboardPNGOffer   = errors.New("clipboard image offer not confirmed")
	clipboardPNGValidation sync.Mutex
)

func describeClipboardPNG(data []byte) (clipboard.PNGMetadata, error) {
	if !clipboardPNGValidation.TryLock() {
		return clipboard.PNGMetadata{}, errors.New("clipboard image validation is busy")
	}
	defer clipboardPNGValidation.Unlock()
	meta, err := clipboard.DescribePNG(data, clipboard.MaxPNGBytes)
	if err != nil {
		return clipboard.PNGMetadata{}, errors.New("invalid clipboard PNG or size or dimensions exceed the limits")
	}
	return meta, nil
}

// InspectClipboardPNG validates selected bytes in memory. It has no Session,
// filesystem, clipboard or network access and returns only review metadata.
func InspectClipboardPNG(data []byte) (string, error) {
	meta, err := describeClipboardPNG(data)
	if err != nil {
		return "", err
	}
	review, err := json.Marshal(struct {
		Size   int    `json:"size"`
		Digest string `json:"digest"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
	}{meta.Size, meta.Digest, meta.Width, meta.Height})
	return string(review), err
}

type clipboardPNGReceipt struct {
	OfferID string    `json:"offer_id"`
	Expires time.Time `json:"expires"`
	clipboard.PNGMetadata
}

// OfferClipboardPNG offers explicitly supplied bytes to one currently paired
// peer. It never accesses the OS clipboard or a file and never retries. Its
// normalized JSON receipt describes a pending offer, not a completed send.
func (s *Session) OfferClipboardPNG(peer, pin string, data []byte) (string, error) {
	if len(peer) == 0 || len(peer) > 100 || strings.TrimSpace(peer) != peer || !utf8.ValidString(peer) ||
		strings.ContainsFunc(peer, unicode.IsControl) || len(pin) != 64 || strings.ToLower(pin) != pin {
		return "", errors.New("choose an explicitly trusted device")
	}
	if _, err := hex.DecodeString(pin); err != nil {
		return "", errors.New("choose an explicitly trusted device")
	}
	if len(data) == 0 || len(data) > clipboard.MaxPNGBytes {
		return "", errors.New("clipboard PNG exceeds the allowed byte size")
	}
	if s == nil || s.ctx == nil || s.ctx.Err() != nil || !s.richOffer.TryLock() {
		return "", errClipboardPNGOffer
	}
	defer s.richOffer.Unlock()
	snapshot := bytes.Clone(data)
	meta, err := describeClipboardPNG(snapshot)
	if err != nil {
		return "", err
	}
	if s.ctx.Err() != nil {
		return "", errClipboardPNGOffer
	}
	body, err := json.Marshal(struct {
		Peer string `json:"peer"`
		Pin  string `json:"target_fingerprint"`
		PNG  []byte `json:"png"`
	}{peer, pin, snapshot})
	if err != nil {
		return "", errClipboardPNGOffer
	}
	raw, err := s.callResponse(s.ctx, http.MethodPost, "clipboard/offer-png", string(body), 1024, 16*time.Second)
	if err != nil || s.ctx.Err() != nil {
		return "", errClipboardPNGOffer
	}
	receipt, ok := decodeClipboardPNGReceipt(raw, meta, time.Now())
	if !ok {
		return "", errClipboardPNGOffer
	}
	normalized, err := json.Marshal(receipt)
	if err != nil || s.ctx.Err() != nil {
		return "", errClipboardPNGOffer
	}
	select {
	case <-s.done:
		return "", errClipboardPNGOffer
	default:
		return string(normalized), nil
	}
}

func decodeClipboardPNGReceipt(raw []byte, meta clipboard.PNGMetadata, now time.Time) (clipboardPNGReceipt, bool) {
	var r clipboardPNGReceipt
	dec := json.NewDecoder(bytes.NewReader(raw))
	allowed := map[string]any{
		"offer_id": &r.OfferID, "expires": &r.Expires, "format": &r.Format,
		"size": &r.Size, "digest": &r.Digest, "width": &r.Width, "height": &r.Height,
	}
	start, err := dec.Token()
	if err != nil || start != json.Delim('{') {
		return clipboardPNGReceipt{}, false
	}
	for dec.More() {
		token, err := dec.Token()
		key, _ := token.(string)
		dst, ok := allowed[key]
		if err != nil || !ok || dec.Decode(dst) != nil {
			return clipboardPNGReceipt{}, false
		}
		delete(allowed, key)
	}
	end, err := dec.Token()
	if len(allowed) != 0 || err != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF ||
		r.PNGMetadata != meta || len(r.OfferID) < 26 || len(r.OfferID) > 128 || strings.ContainsFunc(r.OfferID, func(c rune) bool {
		return !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7')
	}) || !now.Before(r.Expires) || r.Expires.After(now.Add(time.Minute)) {
		return clipboardPNGReceipt{}, false
	}
	return r, true
}
