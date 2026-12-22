package clipboard

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

// RichPendingMeta describes a single frozen offer, never a source path.
type RichPendingMeta struct {
	Metadata
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
}

func (m RichPendingMeta) Valid(capBytes int) bool {
	if len(m.Digest) != 64 || strings.ToLower(m.Digest) != m.Digest || m.Size <= 0 || m.Size > capBytes {
		return false
	}
	if _, e := hex.DecodeString(m.Digest); e != nil {
		return false
	}
	switch m.Format {
	case "png":
		return m.Width > 0 && m.Height > 0 && m.Width <= MaxPNGDimension && m.Height <= MaxPNGDimension && m.Width*m.Height <= MaxPNGPixels && m.Name == "" && m.SizeBytes == 0
	case "file-ref":
		return m.Width == 0 && m.Height == 0 && m.Name != "" && len(m.Name) <= 240 && utf8.ValidString(m.Name) && m.SizeBytes >= 0
	}
	return false
}
func (m RichPendingMeta) PNGMeta() PNGMetadata {
	return PNGMetadata{Format: m.Format, Size: m.Size, Digest: m.Digest, Width: m.Width, Height: m.Height}
}

type RichPendingRequest struct {
	Generation string           `json:"generation"`
	Expected   *RichPendingMeta `json:"expected,omitempty"`
}
type RichPendingResponse struct {
	State string           `json:"state"`
	Meta  *RichPendingMeta `json:"meta,omitempty"`
	PNG   []byte           `json:"png,omitempty"`
}

// DecodeRichPending rejects duplicate keys (including nested metadata),
// unknown fields and trailing values before decoding the bounded message.
func DecodeRichPending(raw []byte, v any) bool {
	if !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var object func(int) bool
	object = func(depth int) bool {
		if depth > 2 {
			return false
		}
		seen := map[string]bool{}
		for d.More() {
			k, e := d.Token()
			s, ok := k.(string)
			if e != nil || !ok || seen[strings.ToLower(s)] {
				return false
			}
			seen[strings.ToLower(s)] = true
			token, e := d.Token()
			if e != nil {
				return false
			}
			if del, ok := token.(json.Delim); ok {
				if del != '{' || !object(depth+1) {
					return false
				}
			}
		}
		t, e := d.Token()
		return e == nil && t == json.Delim('}')
	}
	t, e := d.Token()
	if e != nil || t != json.Delim('{') || !object(0) || d.Decode(new(any)) != io.EOF {
		return false
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}
