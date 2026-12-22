package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const draftAutoReviewedRoute = "clipboard/auto/reviewed"

type draftPolicyStatus struct {
	Enabled        *bool  `json:"auto_sync"`
	Paused         *bool  `json:"paused"`
	Eligible       *bool  `json:"target_eligible"`
	ExplicitSource bool   `json:"explicit_text_source"`
	Excluded       *bool  `json:"explicit_source_excluded"`
	Peer           string `json:"peer"`
	Fingerprint    string `json:"fingerprint"`
	Runtime        string `json:"runtime"`
	RuntimeReason  string `json:"runtime_reason"`
	Revision       string `json:"review_revision"`
}

type DraftPolicyReceipt struct {
	State string `json:"state"`
}

type draftPolicyReview struct {
	Action                               string
	Revision                             string
	CurrentPeer, CurrentPin, CurrentMode string
	RequestedPeer, RequestedPin          string
}

func validDraftPolicyPeer(peer, pin string) bool {
	return peer != "" && len(peer) <= 100 && utf8.ValidString(peer) && !strings.ContainsFunc(peer, unicode.IsControl) && validBookPin(pin) && strings.ToLower(pin) == pin
}

func (s draftPolicyStatus) valid() bool {
	return s.Enabled != nil && s.Paused != nil && s.Eligible != nil && s.Excluded != nil && s.ExplicitSource &&
		s.Runtime == "not_implemented" && s.RuntimeReason == "source_provenance_unavailable" && validBookPin(s.Revision) && strings.ToLower(s.Revision) == s.Revision &&
		((s.Peer == "" && s.Fingerprint == "" && !*s.Eligible) || validDraftPolicyPeer(s.Peer, s.Fingerprint))
}

func (s draftPolicyStatus) mode() string {
	enabled := "disabled"
	if *s.Enabled {
		enabled = "enabled"
	}
	paused := "not paused"
	if *s.Paused {
		paused = "paused"
	}
	return enabled + ", " + paused
}

// Keep both full identities in the native review, without allowing a device
// label to insert invisible controls or spoof the dialog's text.
func (r draftPolicyReview) message() string {
	prior := "No saved target"
	if r.CurrentPeer != "" {
		prior = fmt.Sprintf("%s\nFingerprint: %s", strconv.QuoteToASCII(r.CurrentPeer), r.CurrentPin)
	}
	proposed := fmt.Sprintf("%s\nFingerprint: %s", strconv.QuoteToASCII(r.RequestedPeer), r.RequestedPin)
	if r.Action == "pause-target" {
		return fmt.Sprintf("Saved policy: %s\n%s\n\nPause this target? Pending automatic offers are cancelled; already retrieved text cannot be recalled. Manual offers are unchanged.", r.CurrentMode, prior)
	}
	return fmt.Sprintf("Saved policy: %s\n%s\n\nEnable automatic clipboard policy for this exact target instead?\n%s\n\nThe selected target becomes the only automatic target. Other clipboard preferences are unchanged. This does not enable OS clipboard monitoring or start a draft copy session. Start draft offers separately.", r.CurrentMode, prior, proposed)
}

// Read and review the actual saved target, not frontend-supplied old state.
// Native confirmation precedes a single guarded daemon transaction. The
// opaque revision stays in Go and is never exposed to the WebView. A stale
// confirmation cannot re-enable an old target or overwrite another update.
func (a *App) reviewDraftClipboardPolicy(action, peer, pin string, confirm func(draftPolicyReview) (bool, error)) (DraftPolicyReceipt, error) {
	var zero DraftPolicyReceipt
	if (action != "enable-target" && action != "pause-target") || !validDraftPolicyPeer(peer, pin) || confirm == nil {
		return zero, errors.New("select an exact paired device for policy review")
	}
	s := &a.clip
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	var before draftPolicyStatus
	if err := a.request(context.Background(), http.MethodPost, "clipboard/auto", map[string]string{"action": "status"}, &before); err != nil || !before.valid() {
		return zero, errors.New("reviewed draft policy is unavailable in this daemon")
	}
	if action == "enable-target" && *before.Excluded {
		return zero, errors.New("app exclusions are configured; unattributed draft sources remain disabled")
	}
	if action == "pause-target" && (before.Peer != peer || before.Fingerprint != pin) {
		return zero, errors.New("select the saved automatic target before pausing it")
	}
	ok, err := confirm(draftPolicyReview{Action: action, Revision: before.Revision, CurrentPeer: before.Peer, CurrentPin: before.Fingerprint, CurrentMode: before.mode(), RequestedPeer: peer, RequestedPin: pin})
	if err != nil {
		return zero, errors.New("draft policy confirmation unavailable")
	}
	if !ok {
		return DraftPolicyReceipt{State: "cancelled"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var after draftPolicyStatus
	if err := a.request(ctx, http.MethodPost, draftAutoReviewedRoute, map[string]string{"action": action, "peer": peer, "fingerprint": pin, "review_revision": before.Revision}, &after); err != nil || !after.valid() || after.Peer != peer || after.Fingerprint != pin {
		return zero, errors.New("draft policy update not confirmed; review the current policy again")
	}
	changed := action == "enable-target" && (!*before.Enabled || *before.Paused || before.Peer != peer || before.Fingerprint != pin) || action == "pause-target" && !*before.Paused
	if changed && before.Revision == after.Revision {
		return zero, errors.New("draft policy update did not return a new review revision")
	}
	if action == "enable-target" {
		if !*after.Enabled || *after.Paused || !*after.Eligible || *after.Excluded {
			return zero, errors.New("draft policy was not enabled as reviewed")
		}
	} else if !*after.Paused || *after.Enabled != *before.Enabled {
		return zero, errors.New("draft policy pause was not confirmed")
	}
	// End a local source that no longer matches the committed target. This
	// only affects future copy events; the daemon already invalidated tickets.
	s.mu.Lock()
	if action == "pause-target" || s.peer != peer || s.pin != pin {
		s.id, s.peer, s.pin, s.deliver = "", "", "", false
	}
	s.mu.Unlock()
	if action == "pause-target" {
		return DraftPolicyReceipt{State: "paused"}, nil
	}
	return DraftPolicyReceipt{State: "enabled"}, nil
}
