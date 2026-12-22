package client

import (
	"bytes"
	"context"
	"deviceshare/internal/clipboard"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const sourceInboxRoute = "clipboard/auto/receive-source"

type SourceInboxItem struct {
	Generation string    `json:"generation"`
	Received   time.Time `json:"received"`
	Expires    time.Time `json:"expires"`
	clipboard.Metadata
}
type SourceInboxStatus struct {
	Enabled     *bool            `json:"enabled"`
	Peer        string           `json:"peer,omitempty"`
	Fingerprint string           `json:"fingerprint,omitempty"`
	Format      string           `json:"format,omitempty"`
	Runtime     string           `json:"runtime"`
	Current     *SourceInboxItem `json:"current,omitempty"`
}

func (s SourceInboxStatus) valid() bool {
	if s.Enabled == nil || s.Runtime != "volatile_application_inbox" {
		return false
	}
	if !*s.Enabled {
		return s.Peer == "" && s.Fingerprint == "" && s.Format == "" && s.Current == nil
	}
	if strings.TrimSpace(s.Peer) == "" || len(s.Peer) > 100 || !utf8.ValidString(s.Peer) || !lowerHex64(s.Fingerprint) || s.Format != "text" {
		return false
	}
	if i := s.Current; i != nil {
		return lowerHex64(i.Generation) && lowerHex64(i.Digest) && i.Format == "text" && i.Size > 0 && i.Size <= clipboard.MaxTextBytes && !i.Received.IsZero() && i.Expires.After(i.Received) && i.Expires.Sub(i.Received) <= 61*time.Second
	}
	return true
}
func sourceInboxStatus(ctx context.Context, state string, q map[string]string) (SourceInboxStatus, error) {
	var v SourceInboxStatus
	raw, _, status, e := callWithReplyHeaders(ctx, state, http.MethodPost, sourceInboxRoute, q, 4096, nil)
	if e != nil || status != 200 || !decodeSourceInboxStrict(raw, &v) || !v.valid() {
		return SourceInboxStatus{}, errors.New("source inbox unavailable or action not confirmed")
	}
	return v, nil
}
func InspectSourceInbox(ctx context.Context, state string) (SourceInboxStatus, error) {
	return sourceInboxStatus(ctx, state, map[string]string{"action": "status"})
}
func EnableSourceInbox(ctx context.Context, state, peer, pin string) (SourceInboxStatus, error) {
	if peer == "" || !lowerHex64(pin) {
		return SourceInboxStatus{}, errors.New("choose an exact paired sender")
	}
	v, e := sourceInboxStatus(ctx, state, map[string]string{"action": "enable", "peer": peer, "fingerprint": pin, "format": "text"})
	if e != nil || !*v.Enabled || v.Peer != peer || v.Fingerprint != pin {
		return SourceInboxStatus{}, errors.New("source inbox enable not confirmed")
	}
	return v, nil
}
func PauseSourceInbox(ctx context.Context, state string, s SourceInboxStatus) (SourceInboxStatus, error) {
	if !s.valid() || !*s.Enabled {
		return SourceInboxStatus{}, errors.New("choose the exact current sender")
	}
	v, e := sourceInboxStatus(ctx, state, map[string]string{"action": "pause", "peer": s.Peer, "fingerprint": s.Fingerprint})
	if e != nil || *v.Enabled {
		return SourceInboxStatus{}, errors.New("source inbox pause not confirmed")
	}
	return v, nil
}
func ClearSourceInbox(ctx context.Context, state string, s SourceInboxStatus) (SourceInboxStatus, error) {
	if !s.valid() || !*s.Enabled || s.Current == nil || !time.Now().Before(s.Current.Expires) {
		return SourceInboxStatus{}, errors.New("source item unavailable")
	}
	v, e := sourceInboxStatus(ctx, state, map[string]string{"action": "clear", "generation": s.Current.Generation})
	if e != nil || !*v.Enabled || v.Peer != s.Peer || v.Fingerprint != s.Fingerprint || v.Current != nil {
		return SourceInboxStatus{}, errors.New("source inbox clear not confirmed")
	}
	return v, nil
}
func ReadSourceInbox(ctx context.Context, state string, s SourceInboxStatus) (string, error) {
	fail := errors.New("source inbox item unavailable or changed")
	if !s.valid() || !*s.Enabled || s.Current == nil || !time.Now().Before(s.Current.Expires) {
		return "", fail
	}
	i := s.Current
	raw, _, status, e := callWithReplyHeaders(ctx, state, http.MethodPost, sourceInboxRoute, map[string]string{"action": "read", "generation": i.Generation}, clipboard.MaxTextBytes*6+1024, nil)
	var out struct {
		State      string    `json:"state"`
		Generation string    `json:"generation"`
		Text       string    `json:"text"`
		Expires    time.Time `json:"expires"`
		clipboard.Metadata
	}
	if e != nil || status != 200 || !decodeSourceInboxStrict(raw, &out) || out.State != "received" || out.Generation != i.Generation || !out.Expires.Equal(i.Expires) || !time.Now().Before(out.Expires) || out.Metadata != i.Metadata || !out.Metadata.Verify(out.Text) {
		return "", fail
	}
	return out.Text, nil
}

// decodeSourceInboxStrict rejects duplicate keys under encoding/json's
// case-insensitive field matching, including nested metadata, as well as
// unknown fields and trailing values before decoding the bounded message.
func decodeSourceInboxStrict(raw []byte, v any) bool {
	if len(raw) > clipboard.MaxTextBytes*6+1024 || !utf8.Valid(raw) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var object func(int) bool
	object = func(depth int) bool {
		if depth > 2 {
			return false
		}
		// The typed status and read shapes contain fewer than a dozen
		// fields per object. Bound key count and length before comparing
		// under Unicode simple folding, which matches encoding/json.
		seen := make([]string, 0, 12)
		for d.More() {
			k, e := d.Token()
			s, ok := k.(string)
			if e != nil || !ok || len(s) > 128 || len(seen) >= 32 {
				return false
			}
			for _, prior := range seen {
				if strings.EqualFold(prior, s) {
					return false
				}
			}
			seen = append(seen, s)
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
