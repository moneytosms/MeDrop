package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const sourceInboxRoute = "clipboard/auto/receive-source"

type SourceInboxItem struct {
	Generation string    `json:"generation"`
	Received   time.Time `json:"received"`
	Expires    time.Time `json:"expires"`
	typedClipboardMetadata
}
type SourceInboxView struct {
	Enabled     *bool            `json:"enabled"`
	Peer        string           `json:"peer,omitempty"`
	Fingerprint string           `json:"fingerprint,omitempty"`
	Format      string           `json:"format,omitempty"`
	Runtime     string           `json:"runtime"`
	Current     *SourceInboxItem `json:"current,omitempty"`
}
type SourceInboxReceipt struct {
	State  string          `json:"state"`
	Status SourceInboxView `json:"status"`
}
type SourceInboxPreview struct {
	State      string    `json:"state"`
	Generation string    `json:"generation"`
	Text       string    `json:"text"`
	Expires    time.Time `json:"expires"`
	typedClipboardMetadata
}

func validSourceInboxKey(v string) bool { return validBookPin(v) && strings.ToLower(v) == v }
func (v SourceInboxView) valid() bool {
	if v.Enabled == nil || v.Runtime != "volatile_application_inbox" {
		return false
	}
	if !*v.Enabled {
		return v.Peer == "" && v.Fingerprint == "" && v.Format == "" && v.Current == nil
	}
	if !validDraftPolicyPeer(v.Peer, v.Fingerprint) || v.Format != "text" {
		return false
	}
	if c := v.Current; c != nil {
		return validSourceInboxKey(c.Generation) && validSourceInboxKey(c.Digest) && c.Format == "text" && c.Size > 0 && c.Size <= 64<<10 && !c.Received.IsZero() && c.Expires.After(c.Received) && c.Expires.Sub(c.Received) <= 61*time.Second
	}
	return true
}
func (a *App) sourceInboxStatus(q map[string]string) (SourceInboxView, error) {
	var out SourceInboxView
	if err := a.request(context.Background(), http.MethodPost, sourceInboxRoute, q, &out); err != nil || !out.valid() {
		return SourceInboxView{}, errors.New("application inbox action unavailable or changed; refresh the exact selection")
	}
	if out.Current != nil && !time.Now().Before(out.Current.Expires) {
		out.Current = nil
	}
	return out, nil
}

// Metadata only. Opening or polling this panel never reads text or OS clipboard.
func (a *App) SourceInboxStatus() (SourceInboxView, error) {
	return a.sourceInboxStatus(map[string]string{"action": "status"})
}

type sourceInboxReview struct {
	Action, Peer, Pin, Generation string
	Size                          int
}

func (r sourceInboxReview) message() string {
	peer := fmt.Sprintf("%s\nFingerprint: %s", strconv.QuoteToASCII(r.Peer), r.Pin)
	switch r.Action {
	case "enable":
		return "Receive app-authored text from this paired sender?\n" + peer + "\n\nOnly the latest text is kept in a volatile application inbox for up to 60 seconds, replacing its previous item. No OS clipboard writing, ambient capture or disk history. Off after daemon restart."
	case "pause":
		return "Pause automatic application inbox receipt from this exact sender?\n" + peer + "\n\nFuture automatic delivery stops and any current volatile text is discarded. Your OS clipboard and manual transfers are unchanged."
	default:
		return fmt.Sprintf("Clear this exact volatile text item from %s?\nGeneration: %s\nBytes: %d\n\nYour OS clipboard and any newer item are unchanged.", peer, r.Generation, r.Size)
	}
}

// Every mutating native method is reviewed against the actual sender state;
// never use an arbitrary WebView peer or session as permission. The core
// enforces the exact sender pin or item generation at its commit point.
func (a *App) reviewSourceInbox(action, peer, pin, generation string, confirm func(sourceInboxReview) (bool, error)) (SourceInboxReceipt, error) {
	var zero SourceInboxReceipt
	if !validDraftPolicyPeer(peer, pin) || confirm == nil || (action != "enable" && action != "pause" && action != "clear") {
		return zero, errors.New("select an exact paired sender to review")
	}
	// A separate native dialog may be open for another clipboard policy. Keep
	// all policy reviews serialized, but do not block read-only status polls.
	a.clip.reviewMu.Lock()
	defer a.clip.reviewMu.Unlock()
	before, err := a.SourceInboxStatus()
	if err != nil {
		return zero, err
	}
	exact := *before.Enabled && before.Peer == peer && before.Fingerprint == pin
	review := sourceInboxReview{Action: action, Peer: peer, Pin: pin, Generation: generation}
	q := map[string]string{"action": action}
	switch action {
	case "enable":
		if *before.Enabled && !exact {
			return zero, errors.New("pause the current application inbox sender before selecting another")
		}
		q["peer"], q["fingerprint"], q["format"] = peer, pin, "text"
	case "pause":
		if !exact {
			return zero, errors.New("application inbox sender changed; refresh before pausing")
		}
		q["peer"], q["fingerprint"] = peer, pin
	case "clear":
		if !exact || !validSourceInboxKey(generation) || before.Current == nil || before.Current.Generation != generation {
			return zero, errors.New("volatile item changed; refresh before clearing")
		}
		review.Size = before.Current.Size
		q["generation"] = generation
	}
	yes, err := confirm(review)
	if err != nil {
		return zero, errors.New("application inbox confirmation unavailable")
	}
	if !yes {
		return SourceInboxReceipt{State: "cancelled", Status: before}, nil
	}
	after, err := a.sourceInboxStatus(q)
	if err != nil {
		return zero, err
	}
	if action == "enable" && (!*after.Enabled || after.Peer != peer || after.Fingerprint != pin) || action == "pause" && *after.Enabled || action == "clear" && (!*after.Enabled || after.Peer != peer || after.Fingerprint != pin || after.Current != nil) {
		return zero, errors.New("application inbox change was not confirmed")
	}
	result := map[string]string{"enable": "enabled", "pause": "paused", "clear": "cleared"}[action]
	return SourceInboxReceipt{State: result, Status: after}, nil
}

// Explicit reveal of the exact reviewed generation. Reconstruct typed literal
// data, verify digest/format and scope against metadata; never render markup.
func (a *App) ReadSourceInbox(peer, pin, generation string) (SourceInboxPreview, error) {
	var zero SourceInboxPreview
	if !validDraftPolicyPeer(peer, pin) || !validSourceInboxKey(generation) {
		return zero, errors.New("invalid volatile inbox selection")
	}
	status, err := a.SourceInboxStatus()
	if err != nil || !*status.Enabled || status.Peer != peer || status.Fingerprint != pin || status.Current == nil || status.Current.Generation != generation {
		return zero, errors.New("volatile item changed or expired; refresh")
	}
	var v SourceInboxPreview
	if err := a.request(context.Background(), http.MethodPost, sourceInboxRoute, map[string]string{"action": "read", "generation": generation}, &v); err != nil || v.State != "received" || v.Generation != generation || v.Format != "text" || !v.typedClipboardMetadata.verify(v.Text) || v.typedClipboardMetadata != status.Current.typedClipboardMetadata || !v.Expires.Equal(status.Current.Expires) || !time.Now().Before(v.Expires) {
		return zero, errors.New("volatile item changed, expired or failed verification")
	}
	return v, nil
}

// Copy is separate explicit UI action. The exact previewed generation and
// digest must still be available; never silently read a newer item.
func (a *App) copySourceInboxReviewed(peer, pin, generation, digest string, write func(string) error) error {
	if !validSourceInboxKey(digest) || write == nil {
		return errors.New("invalid volatile inbox copy review")
	}
	v, err := a.ReadSourceInbox(peer, pin, generation)
	if err != nil || v.Digest != digest {
		return errors.New("reviewed volatile item changed; nothing copied")
	}
	if err := write(v.Text); err != nil {
		return errors.New("clipboard write not confirmed")
	}
	return nil
}
