package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

// ClipboardPreview contains text only. HTML is source, not executable markup,
// and a URL is never treated as a navigation or download request.
type ClipboardPreview struct {
	Format string `json:"format"`
	Text   string `json:"text"`
}

type typedClipboardMetadata struct {
	Format string `json:"format"`
	Size   int    `json:"size"`
	Digest string `json:"digest"`
}

func clipboardPreviewPayloadOK(text string) bool {
	return text != "" && len(text) <= 64<<10 && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func (m typedClipboardMetadata) verify(text string) bool {
	if !clipboardPreviewPayloadOK(text) {
		return false
	}
	if m.Format == "" {
		return m.Size == 0 && m.Digest == ""
	}
	if m.Format != "text" && m.Format != "html" && m.Format != "url" {
		return false
	}
	if m.Size != len(text) || m.Format == "url" && m.Size > 2<<10 {
		return false
	}
	digest := sha256.Sum256([]byte(text))
	return m.Digest == hex.EncodeToString(digest[:])
}

// OfferTypedClipboard offers only the text the user selected in the composer.
// The daemon validates the format's content and the chosen peer atomically.
func (a *App) OfferTypedClipboard(peer, pin, format, text string) (ClipboardOfferReceipt, error) {
	var out struct {
		ClipboardOfferReceipt
		typedClipboardMetadata
	}
	if peer == "" || !validBookPin(pin) {
		return ClipboardOfferReceipt{}, errors.New("select a verified peer")
	}
	if (format != "html" && format != "url") || !clipboardPreviewPayloadOK(text) {
		return ClipboardOfferReceipt{}, errors.New("provide valid HTML source or an HTTP(S) URL")
	}
	fields := map[string]string{"peer": peer, "target_fingerprint": pin, "format": format, "text": text}
	if err := a.request(context.Background(), http.MethodPost, "clipboard/offer", fields, &out); err != nil {
		return ClipboardOfferReceipt{}, err
	}
	if !validOfferID(out.OfferID) || out.Expires.IsZero() || out.Format != format || !out.typedClipboardMetadata.verify(text) {
		return ClipboardOfferReceipt{}, errors.New("daemon did not return a matching clipboard offer receipt")
	}
	return out.ClipboardOfferReceipt, nil
}

// PullClipboardPreview verifies the daemon's format and integrity metadata but
// never writes to the system clipboard. Legacy untyped text remains supported.
func (a *App) PullClipboardPreview(peer, pin string) (ClipboardPreview, error) {
	if peer == "" || !validBookPin(pin) {
		return ClipboardPreview{}, errors.New("select a verified peer")
	}
	var out struct {
		typedClipboardMetadata
		Text        string `json:"text"`
		PNG         []byte `json:"png"`
		FileRef     any    `json:"file_ref"`
		FileRequest any    `json:"file_request"`
	}
	fields := map[string]string{"peer": peer, "target_fingerprint": pin}
	if err := a.request(context.Background(), http.MethodPost, "clipboard/pull", fields, &out); err != nil {
		return ClipboardPreview{}, err
	}
	if !out.typedClipboardMetadata.verify(out.Text) || len(out.PNG) != 0 || out.FileRef != nil || out.FileRequest != nil {
		return ClipboardPreview{}, errors.New("daemon did not return a supported clipboard preview")
	}
	format := out.Format
	if format == "" {
		format = "text"
	}
	return ClipboardPreview{format, out.Text}, nil
}
