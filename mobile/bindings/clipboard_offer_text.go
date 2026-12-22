package bindings

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

var errClipboardTextOffer = errors.New("clipboard text offer not confirmed")

func describeClipboardText(format, text string) (clipboard.Metadata, error) {
	if format != "text" && format != "html" && format != "url" {
		return clipboard.Metadata{}, errors.New("choose text, HTML source or HTTP(S) URL")
	}
	meta, e := clipboard.Describe(format, text)
	if e != nil {
		return clipboard.Metadata{}, errors.New("invalid clipboard text, format or byte count")
	}
	return meta, nil
}

// InspectClipboardText validates only explicitly supplied composer text. It has
// no Session, filesystem, networking or operating system clipboard access.
func InspectClipboardText(format, text string) (string, error) {
	meta, e := describeClipboardText(format, text)
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(meta)
	return string(raw), e
}

type clipboardTextReceipt struct {
	OfferID string    `json:"offer_id"`
	Expires time.Time `json:"expires"`
	clipboard.Metadata
}

func decodeClipboardTextReceipt(raw []byte, meta clipboard.Metadata, now time.Time) (clipboardTextReceipt, bool) {
	var r clipboardTextReceipt
	if !utf8.Valid(raw) {
		return r, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	fields := map[string]any{"offer_id": &r.OfferID, "expires": &r.Expires, "format": &r.Format, "size": &r.Size, "digest": &r.Digest}
	start, e := dec.Token()
	if e != nil || start != json.Delim('{') {
		return r, false
	}
	for dec.More() {
		key, e := dec.Token()
		name, _ := key.(string)
		dst, ok := fields[name]
		if e != nil || !ok || dec.Decode(dst) != nil {
			return r, false
		}
		delete(fields, name)
	}
	end, e := dec.Token()
	if e != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF || len(fields) != 0 || r.Metadata != meta ||
		len(r.OfferID) < 26 || len(r.OfferID) > 128 || strings.ContainsFunc(r.OfferID, func(c rune) bool { return !(c >= 'A' && c <= 'Z' || c >= '2' && c <= '7') }) ||
		!now.Before(r.Expires) || r.Expires.After(now.Add(time.Minute)) {
		return clipboardTextReceipt{}, false
	}
	return r, true
}

// OfferClipboardText stages exact literal composer text for one paired device.
// HTML is never rendered and URLs never opened. No ambient clipboard read,
// automatic send or retry. The receipt only confirms a pending offer.
func (s *Session) OfferClipboardText(peer, pin, format, text string) (string, error) {
	if len(peer) == 0 || len(peer) > 100 || strings.TrimSpace(peer) != peer || !utf8.ValidString(peer) || strings.ContainsFunc(peer, unicode.IsControl) ||
		len(pin) != 64 || strings.ToLower(pin) != pin {
		return "", errors.New("choose an explicitly trusted device")
	}
	if _, e := hex.DecodeString(pin); e != nil {
		return "", errors.New("choose an explicitly trusted device")
	}
	if s == nil || s.ctx == nil || s.ctx.Err() != nil || !s.richOffer.TryLock() {
		return "", errClipboardTextOffer
	}
	defer s.richOffer.Unlock()
	meta, e := describeClipboardText(format, text)
	if e != nil {
		return "", e
	}
	if s.ctx.Err() != nil {
		return "", errClipboardTextOffer
	}
	body, e := json.Marshal(map[string]string{"peer": peer, "target_fingerprint": pin, "format": format, "text": text})
	if e != nil {
		return "", errClipboardTextOffer
	}
	raw, e := s.callResponse(s.ctx, http.MethodPost, "clipboard/offer", string(body), 1024, 16*time.Second)
	if e != nil || s.ctx.Err() != nil {
		return "", errClipboardTextOffer
	}
	receipt, ok := decodeClipboardTextReceipt(raw, meta, time.Now())
	if !ok {
		return "", errClipboardTextOffer
	}
	normalized, e := json.Marshal(receipt)
	if e != nil || s.ctx.Err() != nil {
		return "", errClipboardTextOffer
	}
	select {
	case <-s.done:
		return "", errClipboardTextOffer
	default:
		return string(normalized), nil
	}
}
