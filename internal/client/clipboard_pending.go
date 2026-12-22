package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync/atomic"
	"unicode/utf8"
)

const pendingClipboardReplyLimit = 1024

// PendingClipboardOffer is an opaque, one-attempt handle tied to the paired
// device and exact pending offer generation. Copies of the handle share the
// same attempt. It does not contain clipboard content or a timestamp.
type PendingClipboardOffer struct {
	attempt *pendingClipboardAttempt
}

type pendingClipboardAttempt struct {
	state, peer, pin, generation string
	used                         atomic.Bool
}

func (PendingClipboardOffer) Format(w fmt.State, _ rune) {
	_, _ = io.WriteString(w, "[clipboard offer handle]")
}

func (PendingClipboardOffer) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

// PeerLabel is suitable for a confirmation prompt. The whole paired name is
// quoted and control characters cannot alter the terminal or prompt.
func (o *PendingClipboardOffer) PeerLabel() string {
	if o == nil || o.attempt == nil {
		return ""
	}
	return strconv.QuoteToASCII(o.attempt.peer)
}

// PeerFingerprint is the exact verified pin used to make this checked handle.
// It is intended only for an explicit identity review, never as an offer token.
func (o *PendingClipboardOffer) PeerFingerprint() string {
	if o == nil || o.attempt == nil {
		return ""
	}
	return o.attempt.pin
}

// CheckClipboardPending performs a metadata-only check. A nil result means
// unknown (including old/unreachable daemons), not proof there is no offer.
func CheckClipboardPending(ctx context.Context, state, peer string) *PendingClipboardOffer {
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return nil
	}
	return CheckClipboardPendingPinned(ctx, state, peer, pin)
}

// CheckClipboardPendingPinned uses the exact full fingerprint already reviewed
// by the caller. It never resolves a possibly re-paired alias to a different
// fingerprint. The daemon checks that the peer is still paired under this pin.
func CheckClipboardPendingPinned(ctx context.Context, state, peer, pin string) *PendingClipboardOffer {
	if peer == "" || !lowerHex64(pin) {
		return nil
	}
	a := &pendingClipboardAttempt{state: state, peer: peer, pin: pin}
	result, generation := decodeClipboardPendingReply(a.post(ctx, "clipboard/pending", "", pendingClipboardReplyLimit))
	if result != "pending" {
		return nil
	}
	a.generation = generation
	return &PendingClipboardOffer{attempt: a}
}

// Decline attempts to decline exactly the checked generation without pulling
// clipboard content. False means decline was not confirmed; do not retry or
// fall back to a pull. Call only after the user confirms this specific offer.
func (o *PendingClipboardOffer) Decline(ctx context.Context) bool {
	if o == nil || o.attempt == nil || !o.attempt.used.CompareAndSwap(false, true) {
		return false
	}
	a := o.attempt
	result, _ := decodeClipboardPendingReply(a.post(ctx, "clipboard/decline-pending", a.generation, pendingClipboardReplyLimit))
	return result == "declined"
}

// AcceptText accepts exactly the checked generation after explicit user
// confirmation and returns verified literal text. It shares Decline's single
// attempt even when the handle is copied. False is unconfirmed, not proof an
// offer was not consumed. Text may contain terminal controls: do not render it
// as markup, open it as a URL, or write it to the clipboard from this method.
func (o *PendingClipboardOffer) AcceptText(ctx context.Context) (string, bool) {
	if o == nil || o.attempt == nil || !o.attempt.used.CompareAndSwap(false, true) {
		return "", false
	}
	a := o.attempt
	return decodeClipboardTextReply(a.post(ctx, "clipboard/accept-pending", a.generation, clipboardTextReplyLimit), true)
}

func (a *pendingClipboardAttempt) post(ctx context.Context, route, generation string, limit int) json.RawMessage {
	payload := struct {
		Peer       string `json:"peer"`
		Pin        string `json:"target_fingerprint"`
		Generation string `json:"generation,omitempty"`
	}{a.peer, a.pin, generation}
	raw, _, status, err := callWithReplyHeaders(ctx, a.state, http.MethodPost, route, payload, limit, nil)
	if err != nil || status != http.StatusOK {
		return nil
	}
	return raw
}

func lowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		b := s[i]
		if !(b >= '0' && b <= '9' || b >= 'a' && b <= 'f') {
			return false
		}
	}
	return true
}

func decodeClipboardPendingReply(raw []byte) (string, string) {
	if len(raw) > pendingClipboardReplyLimit || !utf8.Valid(raw) {
		return "", ""
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if first, err := d.Token(); err != nil || first != json.Delim('{') {
		return "", ""
	}
	seen := map[string]string{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || (name != "state" && name != "generation") {
			return "", ""
		}
		if _, duplicate := seen[name]; duplicate {
			return "", ""
		}
		var value *string
		if d.Decode(&value) != nil || value == nil {
			return "", ""
		}
		seen[name] = *value
	}
	if last, err := d.Token(); err != nil || last != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return "", ""
	}
	switch seen["state"] {
	case "unknown", "declined":
		if len(seen) == 1 {
			return seen["state"], ""
		}
	case "pending":
		if len(seen) == 2 && lowerHex64(seen["generation"]) {
			return "pending", seen["generation"]
		}
	}
	return "", ""
}
