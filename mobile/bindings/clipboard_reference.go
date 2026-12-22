package bindings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
	"deviceshare/internal/clipboard"
)

var errFileReference = errors.New("file reference operation not confirmed")

func validReferencePeer(peer, pin string) bool {
	return peer != "" && len(peer) <= 100 && strings.TrimSpace(peer) == peer && utf8.ValidString(peer) && !strings.ContainsFunc(peer, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) && historyDigest(pin)
}

// InspectFileReference does not inspect any file or filesystem.
func InspectFileReference(name string, size int64) (string, error) {
	meta, e := client.DescribeClipboardFileRef(client.ClipboardFileRef{Name: name, SizeBytes: size})
	if e != nil {
		return "", errFileReference
	}
	raw, e := json.Marshal(meta)
	return string(raw), e
}

// OfferFileReference shares metadata only, for the exact reviewed recipient.
func (s *Session) OfferFileReference(peer, pin, name string, size int64) (string, error) {
	if !validReferencePeer(peer, pin) || s == nil || s.ctx == nil || s.ctx.Err() != nil || !s.richOffer.TryLock() {
		return "", errFileReference
	}
	defer s.richOffer.Unlock()
	ref := client.ClipboardFileRef{Name: name, SizeBytes: size}
	meta, e := client.DescribeClipboardFileRef(ref)
	if e != nil {
		return "", errFileReference
	}
	body, _ := json.Marshal(map[string]any{"peer": peer, "target_fingerprint": pin, "file_ref": ref})
	raw, e := s.callResponse(s.ctx, http.MethodPost, "clipboard/offer-file-ref", string(body), 1024, 16*time.Second)
	if e != nil || s.ctx.Err() != nil {
		return "", errFileReference
	}
	receipt, ok := decodeClipboardTextReceipt(raw, meta, time.Now())
	if !ok {
		return "", errFileReference
	}
	normalized, e := json.Marshal(receipt)
	return string(normalized), e
}

// FileReferenceReview holds an opaque, one-use request capability in Go only.
// No token is exposed through serialization, Android UI, filesystem or logs.
type FileReferenceReview struct {
	engine      *Session
	peer, pin   string
	reference   *client.ClipboardFileRef
	meta        clipboard.Metadata
	text, token string
	expires     time.Time
	mutex       sync.Mutex
	used        bool
}

func (r *FileReferenceReview) Name() string {
	if r.reference == nil {
		return ""
	}
	return r.reference.Name
}
func (r *FileReferenceReview) AdvertisedSize() int64 {
	if r.reference == nil {
		return 0
	}
	return r.reference.SizeBytes
}
func (r *FileReferenceReview) Digest() string { return r.meta.Digest }
func (r *FileReferenceReview) Format() string {
	if r.meta.Format == "" {
		return "text"
	}
	return r.meta.Format
}
func (r *FileReferenceReview) Text() string { return r.text }
func (r *FileReferenceReview) Expires() string {
	if r.expires.IsZero() {
		return ""
	}
	return r.expires.Format(time.RFC3339)
}
func (r *FileReferenceReview) CanRequest() bool {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	return !r.used && r.token != "" && time.Now().Before(r.expires)
}
func (r *FileReferenceReview) Discard() {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.used = true
	r.token = ""
}

func decodeReferenceReview(raw []byte, now time.Time) (*FileReferenceReview, error) {
	var v struct {
		client.ClipboardFileRefPull
		Ticket *struct {
			Token   string    `json:"token"`
			Expires time.Time `json:"expires"`
		} `json:"file_request,omitempty"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if !utf8.Valid(raw) || d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
		return nil, errFileReference
	}
	r := &FileReferenceReview{reference: v.FileRef, meta: v.Metadata, text: v.Text}
	if v.FileRef == nil {
		if v.Ticket != nil || v.Format == "file-ref" || !v.Metadata.Verify(v.Text) {
			return nil, errFileReference
		}
		return r, nil
	}
	meta, e := client.DescribeClipboardFileRef(*v.FileRef)
	if e != nil || meta != v.Metadata || v.Text != "" {
		return nil, errFileReference
	}
	if v.Ticket != nil {
		t := v.Ticket
		if len(t.Token) < 26 || len(t.Token) > 64 || strings.ContainsFunc(t.Token, func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7') }) || !now.Before(t.Expires) || t.Expires.After(now.Add(time.Minute)) {
			return nil, errFileReference
		}
		r.token = t.Token
		r.expires = t.Expires
	}
	return r, nil
}

// PullFileReference consumes the current offer explicitly; text may also be
// returned. No notice, transfer, clipboard change or retry is triggered.
func (s *Session) PullFileReference(peer, pin string) (*FileReferenceReview, error) {
	if !validReferencePeer(peer, pin) || s == nil || s.ctx == nil || s.ctx.Err() != nil || !s.richPull.TryLock() {
		return nil, errFileReference
	}
	defer s.richPull.Unlock()
	body, _ := json.Marshal(map[string]any{"peer": peer, "target_fingerprint": pin, "accept_file_ref": true, "requestable_file_ref": true})
	raw, e := s.callResponse(s.ctx, http.MethodPost, "clipboard/pull", string(body), clipboard.MaxTextBytes*6+1024, 16*time.Second)
	if e != nil || s.ctx.Err() != nil {
		return nil, errFileReference
	}
	r, e := decodeReferenceReview(raw, time.Now())
	if e != nil {
		return nil, e
	}
	r.engine = s
	r.peer = peer
	r.pin = pin
	return r, nil
}

// NotifyFileReference requires the same reviewed metadata and exact pin. Mark
// the local capability used before attempting, even if the response is lost.
func (s *Session) NotifyFileReference(r *FileReferenceReview, peer, pin, digest string) error {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil || r == nil || r.engine != s || peer != r.peer || pin != r.pin || digest != r.meta.Digest {
		return errFileReference
	}
	r.mutex.Lock()
	if r.used || r.token == "" || !time.Now().Before(r.expires) {
		r.mutex.Unlock()
		return errFileReference
	}
	token := r.token
	r.used = true
	r.token = ""
	r.mutex.Unlock()
	body, _ := json.Marshal(map[string]string{"peer": peer, "target_fingerprint": pin, "token": token})
	raw, e := s.callResponse(s.ctx, http.MethodPost, "clipboard/file-requests", string(body), 2048, 16*time.Second)
	if e != nil || s.ctx.Err() != nil {
		return errFileReference
	}
	var v map[string]json.RawMessage
	if json.Unmarshal(raw, &v) != nil || len(v) != 1 || string(v["requested"]) != "true" {
		return errFileReference
	}
	return nil
}
