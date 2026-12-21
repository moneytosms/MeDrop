package client

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"deviceshare/internal/clipboard"
)

type TypedClipboardOffer struct {
	OfferID string    `json:"offer_id"`
	Expires time.Time `json:"expires"`
	clipboard.Metadata
}

// This is an explicit one-time offer. HTML remains inert text, URLs are
// not opened, and the saved peer identity is checked at offer commit.
func OfferTypedClipboard(ctx context.Context, state, peer, format, text string) (TypedClipboardOffer, error) {
	var result TypedClipboardOffer
	if format == "" {
		return result, errors.New("choose text, html, or url")
	}
	meta, err := clipboard.Describe(format, text)
	if err != nil {
		return result, err
	}
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return result, err
	}
	raw, err := Call(ctx, state, "POST", "clipboard/offer", map[string]string{"peer": peer, "target_fingerprint": pin, "format": format, "text": text})
	if err != nil {
		return result, err
	}
	if json.Unmarshal(raw, &result) != nil || result.Metadata != meta || result.OfferID == "" || result.Expires.IsZero() {
		return TypedClipboardOffer{}, errors.New("invalid typed clipboard offer receipt")
	}
	return result, nil
}
