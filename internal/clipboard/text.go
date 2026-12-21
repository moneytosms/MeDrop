// Package clipboard validates manually shared payloads without accessing the OS.
package clipboard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxTextBytes = 64 << 10
const maxURLBytes = 2 << 10

// Metadata is zero for legacy text. HTML remains untrusted text, not rendered
// markup; consumers must not render it directly or automatically open URLs.
type Metadata struct {
	Format string `json:"format,omitempty"`
	Size   int    `json:"size,omitempty"`
	Digest string `json:"digest,omitempty"`
}

// Describe validates a textual offer and computes its declared UTF-8 byte count
// and SHA-256 digest. Legacy clients send no format and receive only text.
func Describe(format, text string) (Metadata, error) {
	if text == "" || len(text) > MaxTextBytes || !utf8.ValidString(text) {
		return Metadata{}, errors.New("provide 1 to 65536 bytes of UTF-8 text")
	}
	switch format {
	case "":
		return Metadata{}, nil
	case "text", "html":
		// The byte cap is identical for both textual formats.
	case "url":
		if len(text) > maxURLBytes || strings.ContainsRune(text, '\\') || strings.ContainsFunc(text, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
		}) {
			return Metadata{}, errors.New("invalid clipboard URL")
		}
		u, err := url.Parse(text)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
			return Metadata{}, errors.New("clipboard URL must be absolute HTTP or HTTPS without credentials")
		}
	default:
		return Metadata{}, errors.New("unsupported clipboard format")
	}
	if strings.ContainsRune(text, 0) {
		return Metadata{}, errors.New("clipboard text must not contain NUL")
	}
	digest := sha256.Sum256([]byte(text))
	return Metadata{Format: format, Size: len(text), Digest: hex.EncodeToString(digest[:])}, nil
}

// Verify checks typed and legacy data received from a peer. The digest is an
// integrity check; it does not establish identity or authorize anything.
func (m Metadata) Verify(text string) bool {
	want, err := Describe(m.Format, text)
	return err == nil && m == want
}
