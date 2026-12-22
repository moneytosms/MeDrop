package bindings

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode/utf8"

	"deviceshare/internal/client"
)

var errSourceInbox = errors.New("source inbox action not confirmed; reload before retrying")

// SourceInboxReview is an opaque current metadata snapshot. The caller cannot
// inject a different generation, pin, expiry or digest into the shared client.
type SourceInboxReview struct {
	engine *Session
	status client.SourceInboxStatus
	mutex  sync.Mutex
	used   bool
}

func (r *SourceInboxReview) Metadata() string {
	raw, e := json.Marshal(r.status)
	if e != nil {
		return ""
	}
	return string(raw)
}
func (r *SourceInboxReview) take(s *Session, generation string, needItem bool) bool {
	if r == nil || r.engine != s || r.status.Enabled == nil || !*r.status.Enabled {
		return false
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.used {
		return false
	}
	if needItem && (r.status.Current == nil || generation != r.status.Current.Generation || !time.Now().Before(r.status.Current.Expires)) {
		return false
	}
	r.used = true
	return true
}
func (s *Session) sourceContext() (context.Context, context.CancelFunc, error) {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil {
		return nil, nil, errSourceInbox
	}
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	return ctx, cancel, nil
}
func (s *Session) InspectSourceInbox() (*SourceInboxReview, error) {
	ctx, cancel, e := s.sourceContext()
	if e != nil {
		return nil, e
	}
	defer cancel()
	v, e := client.InspectSourceInbox(ctx, s.state)
	if e != nil {
		return nil, errSourceInbox
	}
	return &SourceInboxReview{engine: s, status: v}, nil
}

// ListSourceInboxPeers lists only paired identities. No discovery and no
// clipboard or network peer operation occurs while inspecting this list.
func (s *Session) ListSourceInboxPeers() (string, error) {
	ctx, cancel, e := s.sourceContext()
	if e != nil {
		return "", e
	}
	defer cancel()
	peers, e := client.ListReviewablePeers(ctx, s.state)
	if e != nil {
		return "", errSourceInbox
	}
	for _, p := range peers {
		if !validReviewedBookPeer(p.Name, p.Fingerprint) {
			return "", errSourceInbox
		}
	}
	raw, e := json.Marshal(peers)
	return string(raw), e
}

func (s *Session) EnableSourceInbox(peer, pin string) (*SourceInboxReview, error) {
	if !validReviewedBookPeer(peer, pin) {
		return nil, errSourceInbox
	}
	ctx, cancel, e := s.sourceContext()
	if e != nil {
		return nil, e
	}
	defer cancel()
	current, e := client.InspectSourceInbox(ctx, s.state)
	if e != nil || *current.Enabled {
		return nil, errSourceInbox
	}
	v, e := client.EnableSourceInbox(ctx, s.state, peer, pin)
	if e != nil {
		return nil, errSourceInbox
	}
	return &SourceInboxReview{engine: s, status: v}, nil
}
func (s *Session) PauseSourceInbox(review *SourceInboxReview, peer, pin string) (*SourceInboxReview, error) {
	if review == nil || review.status.Peer != peer || review.status.Fingerprint != pin || !review.take(s, "", false) {
		return nil, errSourceInbox
	}
	ctx, cancel, e := s.sourceContext()
	if e != nil {
		return nil, e
	}
	defer cancel()
	v, e := client.PauseSourceInbox(ctx, s.state, review.status)
	if e != nil {
		return nil, errSourceInbox
	}
	return &SourceInboxReview{engine: s, status: v}, nil
}
func (s *Session) ClearSourceInbox(review *SourceInboxReview, generation, digest string) (*SourceInboxReview, error) {
	if review == nil || review.status.Current == nil || review.status.Current.Digest != digest || !review.take(s, generation, true) {
		return nil, errSourceInbox
	}
	ctx, cancel, e := s.sourceContext()
	if e != nil {
		return nil, e
	}
	defer cancel()
	v, e := client.ClearSourceInbox(ctx, s.state, review.status)
	if e != nil {
		return nil, errSourceInbox
	}
	return &SourceInboxReview{engine: s, status: v}, nil
}

// ReadSourceInboxPreview verifies the exact complete payload in the shared
// client, then returns only a bounded literal excerpt. No OS clipboard write,
// disk/history or automatic polling occurs.
func (s *Session) ReadSourceInboxPreview(review *SourceInboxReview, generation, digest string) (string, error) {
	if review == nil || review.status.Current == nil || review.status.Current.Digest != digest || !review.take(s, generation, true) {
		return "", errSourceInbox
	}
	ctx, cancel, e := s.sourceContext()
	if e != nil {
		return "", e
	}
	defer cancel()
	text, e := client.ReadSourceInbox(ctx, s.state, review.status)
	if e != nil || !utf8.ValidString(text) {
		return "", errSourceInbox
	}
	runes := []rune(text)
	if len(runes) > 2048 {
		return string(runes[:2048]), nil
	}
	return text, nil
}
