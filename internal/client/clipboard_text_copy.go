package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

// PullClipboardTextForCopy requests one offer using the exact paired identity.
// It only returns verified text, including HTML source and URLs as literals.
// A failed or unsupported reply may still have consumed the one-time offer.
func PullClipboardTextForCopy(ctx context.Context, state, peer string) (string, error) {
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return "", errors.New("could not verify the paired device; no offer was requested")
	}
	raw, _, status, err := callWithReplyHeaders(ctx, state, http.MethodPost, "clipboard/pull", map[string]string{
		"peer": peer, "target_fingerprint": pin,
	}, clipboardTextReplyLimit, nil)
	if err != nil || status != http.StatusOK {
		return "", errors.New("could not confirm receipt of a text offer; the offer may have been consumed")
	}
	s, ok := decodeClipboardTextForCopy(raw)
	if !ok {
		return "", errors.New("received an unsupported or invalid text offer; the offer may have been consumed")
	}
	return s, nil
}

func decodeClipboardTextForCopy(raw []byte) (string, bool) {
	return decodeClipboardTextReply(raw, false)
}

const clipboardTextReplyLimit = clipboard.MaxTextBytes*6 + 1024

// Checked accepts require a success state and all canonical metadata fields.
// The pre-existing copy path accepts the historical text-only shape as well.
func decodeClipboardTextReply(raw []byte, accepting bool) (string, bool) {
	if len(raw) > clipboardTextReplyLimit || !utf8.Valid(raw) {
		return "", false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return "", false
	}
	var body struct {
		Text  *string `json:"text"`
		State string  `json:"state"`
		clipboard.Metadata
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return "", false
		}
		seen[name] = true
		var dst any
		switch name {
		case "state":
			if !accepting {
				return "", false
			}
			dst = &body.State
		case "text":
			dst = &body.Text
		case "format":
			dst = &body.Format
		case "size":
			dst = &body.Size
		case "digest":
			dst = &body.Digest
		default:
			return "", false
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, dst) != nil {
			return "", false
		}
	}
	last, err := d.Token()
	if err != nil || last != json.Delim('}') || d.Decode(new(any)) != io.EOF || body.Text == nil || strings.ContainsRune(*body.Text, 0) {
		return "", false
	}
	if accepting {
		if len(seen) != 5 || body.State != "accepted" || body.Format == "" {
			return "", false
		}
	} else if len(seen) != 1 && (len(seen) != 4 || body.Format == "") {
		return "", false
	}
	// Describe/Verify admit text, HTML source and HTTP(S) URLs. Legacy text
	// has no digest, so Verify enforces only the supported text constraints.
	if !body.Metadata.Verify(*body.Text) {
		return "", false
	}
	return *body.Text, true
}
