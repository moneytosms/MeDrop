package main

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The desktop owns this ephemeral selection, never the OS clipboard. Every
// copied draft selection requires an independent daemon-side policy ticket.
type draftSourceSession struct {
	mu            sync.Mutex
	reviewMu      sync.Mutex
	id, peer, pin string
	deliver       bool
}

type DraftClipboardReceipt struct {
	State        string     `json:"state"`
	OfferID      string     `json:"offer_id,omitempty"`
	Expires      *time.Time `json:"expires,omitempty"`
	AutoDelivery string     `json:"auto_delivery,omitempty"`
}

const draftClipboardRoute = "clipboard/auto/source"

// Retain fail-closed legacy bindings for stale frontend assets. Do not read
// the ambient clipboard or queue data through the older bypass path.
func (a *App) StartClipboardForwarding(_, _ string) error {
	return errors.New("ambient clipboard forwarding is unavailable; use a reviewed draft source")
}
func (a *App) PollClipboardForwarding() error {
	return errors.New("ambient clipboard forwarding is unavailable")
}
func (a *App) StopClipboardForwarding() {}

// StartDraftClipboardForwarding authorizes just a UI draft selection for an
// already configured automatic policy. It never enables or retargets the
// persistent policy on behalf of the user.
func (a *App) StartDraftClipboardForwarding(peer, pin string) (string, error) {
	return a.startDraftClipboardSource(peer, pin, false)
}

func (a *App) draftSourceReady(peer, pin string, deliver bool) error {
	if !validDraftPolicyPeer(peer, pin) {
		return errors.New("select a paired device and compare its fingerprint")
	}
	var status struct {
		Enabled                bool   `json:"auto_sync"`
		Paused                 *bool  `json:"paused"`
		Eligible               bool   `json:"target_eligible"`
		ExplicitSource         bool   `json:"explicit_text_source"`
		ExplicitSourceExcluded bool   `json:"explicit_source_excluded"`
		Peer                   string `json:"peer"`
		Fingerprint            string `json:"fingerprint"`
	}
	if err := a.request(context.Background(), http.MethodPost, "clipboard/auto", map[string]string{"action": "status"}, &status); err != nil || !status.Enabled || status.Paused == nil || *status.Paused || !status.Eligible || !status.ExplicitSource || status.ExplicitSourceExcluded || status.Peer != peer || status.Fingerprint != pin {
		return errors.New("review and enable the automatic clipboard policy for this exact device first; app exclusions disable draft sources")
	}
	if deliver {
		// Read-only capability check. Older cores never receive a delivery event
		// and are not silently downgraded to ordinary source offers.
		if _, err := a.SourceInboxStatus(); err != nil {
			return errors.New("application inbox delivery is unavailable in this daemon")
		}
	}
	return nil
}

func (a *App) startDraftClipboardSource(peer, pin string, deliver bool) (string, error) {
	s := &a.clip
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := a.draftSourceReady(peer, pin, deliver); err != nil {
		return "", err
	}
	s.id, s.peer, s.pin, s.deliver = rand.Text(), peer, pin, deliver
	return s.id, nil
}

// Delivery is a distinct, native-reviewed opt-in, never inferred from the
// manual draft session. Recheck current core policy after the review.
func (a *App) startReviewedDraftDelivery(peer, pin string, confirm func() (bool, error)) (string, error) {
	if confirm == nil {
		return "", errors.New("delivery confirmation unavailable")
	}
	a.clip.reviewMu.Lock()
	defer a.clip.reviewMu.Unlock()
	if err := a.draftSourceReady(peer, pin, true); err != nil {
		return "", err
	}
	yes, err := confirm()
	if err != nil {
		return "", errors.New("delivery confirmation unavailable")
	}
	if !yes {
		return "", nil
	}
	return a.startDraftClipboardSource(peer, pin, true)
}

// Stop only the reviewed UI session. An earlier copy event may already have
// published its one-time offer, which can be cancelled separately.
func (a *App) StopDraftClipboardForwarding(id string) {
	s := &a.clip
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == id {
		s.id, s.peer, s.pin, s.deliver = "", "", "", false
	}
}

// OfferCopiedDraft takes literal text from the selected app-owned composer,
// never a native clipboard read. No input, ticket or raw daemon errors are
// returned to the WebView. A stale session cannot publish to a replacement.
func (a *App) OfferCopiedDraft(id, text string) (DraftClipboardReceipt, error) {
	var out DraftClipboardReceipt
	s := &a.clip
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.id == "" || s.id != id || !clipboardPreviewPayloadOK(text) {
		return out, errors.New("draft source unavailable or invalid text")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var prep struct {
		State    string    `json:"state"`
		Ticket   string    `json:"ticket"`
		MaxBytes int       `json:"max_bytes"`
		Expires  time.Time `json:"expires"`
	}
	prepare := "prepare"
	if s.deliver {
		prepare = "prepare-deliver"
	}
	if err := a.request(ctx, http.MethodPost, draftClipboardRoute, map[string]string{"action": prepare, "peer": s.peer, "fingerprint": s.pin}, &prep); err != nil || prep.State != "ready" || !validBookPin(prep.Ticket) || strings.ToLower(prep.Ticket) != prep.Ticket || prep.MaxBytes < 1 || prep.MaxBytes > 64<<10 || !time.Now().Before(prep.Expires) || prep.Expires.After(time.Now().Add(31*time.Second)) {
		return out, errors.New("draft copy not offered; check the selected target, pause, exclusions and pending offer")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = a.request(cleanup, http.MethodPost, draftClipboardRoute, map[string]string{"action": "discard", "ticket": prep.Ticket}, nil)
	}()
	if len(text) > prep.MaxBytes {
		return out, errors.New("draft selection exceeds the configured limit")
	}
	if err := a.request(ctx, http.MethodPost, draftClipboardRoute, map[string]string{"action": "offer", "ticket": prep.Ticket, "text": text}, &out); err != nil {
		return DraftClipboardReceipt{}, errors.New("draft offer was not confirmed; do not replay")
	}
	deliveryOK := (!s.deliver && out.AutoDelivery == "") || (s.deliver && (out.AutoDelivery == "received" || out.AutoDelivery == "not_confirmed"))
	if out.State == "offered" && deliveryOK && validOfferID(out.OfferID) && out.Expires != nil && time.Now().Before(*out.Expires) && !out.Expires.After(time.Now().Add(61*time.Second)) {
		return out, nil
	}
	if out.State == "skipped" && out.OfferID == "" && out.Expires == nil && out.AutoDelivery == "" {
		return out, nil
	}
	return DraftClipboardReceipt{}, errors.New("draft offer receipt was invalid; do not replay")
}
