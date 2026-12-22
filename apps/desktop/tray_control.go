package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Tray status is a narrow local projection. No payload, path, token, raw
// daemon error, or clipboard content is returned to resident launchers.
type trayQueueSummary struct {
	Active         int `json:"active"`
	Queued         int `json:"queued"`
	Paused         int `json:"paused"`
	RecentFinished int `json:"recent_finished"`
}
type trayDraftTarget struct {
	DisplayPeer string `json:"display_peer"`
	Fingerprint string `json:"fingerprint"`
	Revision    string `json:"revision"`
}
type trayStatus struct {
	DaemonOnline    bool              `json:"daemon_online"`
	Transfers       *trayQueueSummary `json:"transfers,omitempty"`
	PendingIncoming *int              `json:"pending_incoming,omitempty"`
	PauseTarget     *trayDraftTarget  `json:"pause_target,omitempty"`
}

func (a *App) traySnapshot(ctx context.Context, now time.Time) trayStatus {
	var result trayStatus
	var identity struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := a.call(ctx, http.MethodGet, "status", nil, &identity, requestOptions{replyLimit: 64 << 10, expectStatus: http.StatusOK}); err != nil || !validIncomingHex(identity.Fingerprint) {
		return result
	}
	result.DaemonOnline = true
	var queue []struct {
		Status  string    `json:"status"`
		Created time.Time `json:"created"`
	}
	if err := a.call(ctx, http.MethodGet, "queue", nil, &queue, requestOptions{replyLimit: 2 << 20, expectStatus: http.StatusOK}); err == nil && queue != nil && len(queue) <= 10000 {
		summary := trayQueueSummary{}
		valid := true
		for _, job := range queue {
			switch job.Status {
			case "sending":
				summary.Active++
			case "queued":
				summary.Queued++
			case "paused":
				summary.Paused++
			case "complete", "failed", "cancelled", "expired":
				if !job.Created.IsZero() && !job.Created.Before(now.Add(-24*time.Hour)) && !job.Created.After(now) {
					summary.RecentFinished++
				}
			default:
				valid = false
			}
		}
		if valid {
			result.Transfers = &summary
		}
	}
	if notices, err := a.listDesktopIncoming(ctx); err == nil {
		pending := 0
		for _, n := range notices {
			if n.State == "pending" {
				pending++
			}
		}
		result.PendingIncoming = &pending
	}
	var policy draftPolicyStatus
	if err := a.call(ctx, http.MethodPost, "clipboard/auto", map[string]string{"action": "status"}, &policy, requestOptions{replyLimit: 64 << 10, expectStatus: http.StatusOK}); err == nil && policy.valid() && *policy.Enabled && !*policy.Paused && policy.Peer != "" {
		result.PauseTarget = &trayDraftTarget{DisplayPeer: strconv.QuoteToASCII(policy.Peer), Fingerprint: policy.Fingerprint, Revision: policy.Revision}
	}
	return result
}

// Called only by the explicit --tray-pause command after the native helper
// has reviewed the full identity from a status snapshot. The revision stays
// pinned from that snapshot through the guarded daemon transaction.
func (a *App) pauseTrayTarget(pin, revision string) (DraftPolicyReceipt, error) {
	if !validIncomingHex(pin) || !validIncomingHex(revision) {
		return DraftPolicyReceipt{}, errors.New("select an exact reviewed target from tray status")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var policy draftPolicyStatus
	if err := a.call(ctx, http.MethodPost, "clipboard/auto", map[string]string{"action": "status"}, &policy, requestOptions{replyLimit: 64 << 10, expectStatus: http.StatusOK}); err != nil || !policy.valid() || policy.Fingerprint != pin || policy.Revision != revision || !*policy.Enabled || *policy.Paused {
		return DraftPolicyReceipt{}, errors.New("saved target changed; refresh tray status and review again")
	}
	return a.reviewDraftClipboardPolicy("pause-target", policy.Peer, pin, func(review draftPolicyReview) (bool, error) {
		// A fresh internal status lookup in reviewDraftClipboardPolicy must
		// still equal the exact reviewed revision before it posts the change.
		if review.Revision != revision || review.CurrentPin != pin || review.CurrentPeer != policy.Peer {
			return false, errors.New("saved target changed")
		}
		return true, nil
	})
}
