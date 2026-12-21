package bindings

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

var errClipboardPreview = errors.New("clipboard preview unavailable")

// ClipboardPreview is an explicitly pulled clipboard offer. The binding keeps
// it in memory and does not write to the inbox or operating system clipboard.
type ClipboardPreview struct {
	format string
	text   string
	png    []byte
	digest string
	size   int64
	width  int64
	height int64
}

func (p *ClipboardPreview) Format() string { return p.format }
func (p *ClipboardPreview) Text() string   { return p.text }

// PNG returns a copy so callers cannot alter the verified preview.
func (p *ClipboardPreview) PNG() []byte    { return bytes.Clone(p.png) }
func (p *ClipboardPreview) Digest() string { return p.digest }
func (p *ClipboardPreview) Size() int64    { return p.size }
func (p *ClipboardPreview) Width() int64   { return p.width }
func (p *ClipboardPreview) Height() int64  { return p.height }

// PullClipboardPreview opts in to PNG for this request only. It does not
// request file references or tickets, nor retry a possibly consumed offer.
func (s *Session) PullClipboardPreview(peer, pin string) (*ClipboardPreview, error) {
	if len(pin) != 64 || len(peer) > 100 || strings.TrimSpace(peer) == "" {
		return nil, errors.New("choose an explicitly trusted device")
	}
	if _, err := hex.DecodeString(pin); err != nil {
		return nil, errors.New("choose an explicitly trusted device")
	}
	if s == nil || s.ctx == nil || s.ctx.Err() != nil || !s.richPull.TryLock() {
		return nil, errClipboardPreview
	}
	defer s.richPull.Unlock()

	body, err := json.Marshal(struct {
		Peer      string `json:"peer"`
		Pin       string `json:"target_fingerprint"`
		AcceptPNG bool   `json:"accept_png"`
	}{peer, pin, true})
	if err != nil {
		return nil, errClipboardPreview
	}
	limit := int64(base64.StdEncoding.EncodedLen(clipboard.MaxPNGBytes) + 1024)
	raw, err := s.callResponse(s.ctx, http.MethodPost, "clipboard/pull", string(body), limit, 16*time.Second)
	if err != nil {
		return nil, errClipboardPreview // Never surface daemon response text or a ticket.
	}
	preview, err := decodeClipboardPreview(raw)
	if err != nil || s.ctx.Err() != nil {
		return nil, errClipboardPreview
	}
	select {
	case <-s.done:
		return nil, errClipboardPreview
	default:
		return preview, nil
	}
}

func decodeClipboardPreview(raw []byte) (*ClipboardPreview, error) {
	var reply struct {
		clipboard.Metadata
		Text        string          `json:"text"`
		PNG         []byte          `json:"png"`
		Width       int             `json:"width"`
		Height      int             `json:"height"`
		FileRef     json.RawMessage `json:"file_ref"`
		FileRequest json.RawMessage `json:"file_request"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &reply) != nil || len(reply.FileRef) != 0 || len(reply.FileRequest) != 0 {
		return nil, errClipboardPreview
	}
	if reply.Format == "png" {
		meta := clipboard.PNGMetadata{Format: reply.Format, Size: reply.Size, Digest: reply.Digest, Width: reply.Width, Height: reply.Height}
		if reply.Text != "" || !clipboard.VerifyPNG(reply.PNG, meta, clipboard.MaxPNGBytes) {
			return nil, errClipboardPreview
		}
		return &ClipboardPreview{format: reply.Format, png: reply.PNG, digest: reply.Digest,
			size: int64(reply.Size), width: int64(reply.Width), height: int64(reply.Height)}, nil
	}
	if len(reply.PNG) != 0 || reply.Width != 0 || reply.Height != 0 || !reply.Metadata.Verify(reply.Text) {
		return nil, errClipboardPreview
	}
	format := reply.Format
	if format == "" {
		format = "text" // Legacy offers have no declared digest.
	}
	return &ClipboardPreview{format: format, text: reply.Text, digest: reply.Digest, size: int64(len(reply.Text))}, nil
}
