package client

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

// ClipboardFileRef is display metadata, not a file path or a download handle.
type ClipboardFileRef struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
}

type ClipboardFileRefOffer struct {
	OfferID string    `json:"offer_id"`
	Expires time.Time `json:"expires"`
	clipboard.Metadata
}

type ClipboardFileRefPull struct {
	FileRef *ClipboardFileRef `json:"file_ref,omitempty"`
	Text    string            `json:"text,omitempty"`
	clipboard.Metadata
}

// DescribeClipboardFileRef validates inert metadata without accessing a source path or filesystem.
func DescribeClipboardFileRef(ref ClipboardFileRef) (clipboard.Metadata, error) {
	return fileRefMetadata(ref)
}

func fileRefMetadata(ref ClipboardFileRef) (clipboard.Metadata, error) {
	if ref.Name == "" || ref.Name == "." || ref.Name == ".." || !utf8.ValidString(ref.Name) ||
		len(ref.Name) > 240 || strings.TrimRight(ref.Name, " .") != ref.Name || strings.ContainsAny(ref.Name, "/\\:<>\"|?*") ||
		strings.ContainsFunc(ref.Name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) || ref.SizeBytes < 0 {
		return clipboard.Metadata{}, errors.New("provide a portable basename and nonnegative size, not a file path")
	}
	stem := strings.ToUpper(strings.TrimRight(strings.SplitN(ref.Name, ".", 2)[0], " ."))
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return clipboard.Metadata{}, errors.New("reserved file reference name")
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9' {
		return clipboard.Metadata{}, errors.New("reserved file reference name")
	}
	b, err := json.Marshal(ref)
	if err != nil {
		return clipboard.Metadata{}, err
	}
	sum := sha256.Sum256(b)
	return clipboard.Metadata{Format: "file-ref", Size: len(b), Digest: hex.EncodeToString(sum[:])}, nil
}

func OfferClipboardFileRef(ctx context.Context, state, peer string, ref ClipboardFileRef) (ClipboardFileRefOffer, error) {
	var out ClipboardFileRefOffer
	meta, err := fileRefMetadata(ref)
	if err != nil {
		return out, err
	}
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return out, err
	}
	raw, err := Call(ctx, state, "POST", "clipboard/offer-file-ref", map[string]any{"peer": peer, "target_fingerprint": pin, "file_ref": ref})
	if err != nil {
		return out, err
	}
	if json.Unmarshal(raw, &out) != nil || out.Metadata != meta || out.OfferID == "" || out.Expires.IsZero() {
		return ClipboardFileRefOffer{}, errors.New("invalid file reference offer receipt")
	}
	return out, nil
}

// This opt-in is additive: a text offer can still be returned and consumed.
// No data is written to the OS clipboard or to a file.
func PullClipboardAllowFileRef(ctx context.Context, state, peer string) (ClipboardFileRefPull, error) {
	return pullClipboardAllowFileRef(ctx, state, map[string]any{"peer": peer, "accept_file_ref": true})
}

// PullClipboardAllowFileRefForPin binds the current additive file-reference
// or text pull to the exact identity reviewed by the terminal user.
func PullClipboardAllowFileRefForPin(ctx context.Context, state, peer, pin string) (ClipboardFileRefPull, error) {
	raw, e := hex.DecodeString(pin)
	if peer == "" || e != nil || len(raw) != 32 {
		return ClipboardFileRefPull{}, errors.New("invalid reviewed paired identity")
	}
	return pullClipboardAllowFileRef(ctx, state, map[string]any{"peer": peer, "target_fingerprint": pin, "accept_file_ref": true})
}
func pullClipboardAllowFileRef(ctx context.Context, state string, payload map[string]any) (ClipboardFileRefPull, error) {
	var out ClipboardFileRefPull
	raw, err := callWithReplyLimit(ctx, state, "POST", "clipboard/pull", payload, clipboard.MaxTextBytes*6+1024)
	if err != nil {
		return out, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(raw) || !json.Valid(raw) || decoder.Decode(&out) != nil {
		return ClipboardFileRefPull{}, errors.New("invalid clipboard response")
	}
	if out.FileRef != nil {
		meta, err := fileRefMetadata(*out.FileRef)
		if err == nil && out.Metadata == meta && out.Text == "" {
			return out, nil
		}
	} else if out.Format != "file-ref" && out.Metadata.Verify(out.Text) {
		return out, nil
	}
	return ClipboardFileRefPull{}, errors.New("invalid clipboard file reference or text response")
}
