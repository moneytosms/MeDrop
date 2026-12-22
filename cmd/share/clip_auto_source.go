package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"deviceshare/internal/client"
	clipdata "deviceshare/internal/clipboard"
)

const clipboardSourceUsage = "usage: clip auto offer-source|deliver-source PAIRED_PEER FULL_FINGERPRINT - (explicit application-supplied text on stdin; never reads the system clipboard)"

func validSourceKey(key string) bool {
	if len(key) != 64 || strings.ToLower(key) != key {
		return false
	}
	_, err := hex.DecodeString(key)
	return err == nil
}

// One invocation is one new user-selected input event. Use this from an editor
// or application which already owns the input; do not pipe an ambient OS
// clipboard watcher. Prepare must succeed before reading local input.
func runClipAutoSource(ctx context.Context, state string, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 4 || (args[0] != "offer-source" && args[0] != "deliver-source") || strings.TrimSpace(args[1]) == "" || !validSourceKey(strings.ToLower(args[2])) || args[3] != "-" {
		return errors.New(clipboardSourceUsage)
	}
	const route = "clipboard/auto/source"
	deliver := args[0] == "deliver-source"
	prepare := "prepare"
	if deliver {
		prepare = "prepare-deliver"
	}
	raw, err := client.Call(ctx, state, "POST", route, map[string]string{"action": prepare, "peer": args[1], "fingerprint": strings.ToLower(args[2])})
	if err != nil {
		return errors.New("explicit source unavailable; check auto-sync policy, target and pending offer")
	}
	var ready struct {
		State    string    `json:"state"`
		Ticket   string    `json:"ticket"`
		MaxBytes int       `json:"max_bytes"`
		Expires  time.Time `json:"expires"`
	}
	now := time.Now()
	if json.Unmarshal(raw, &ready) != nil || ready.State != "ready" || !validSourceKey(ready.Ticket) || ready.MaxBytes < 1 || ready.MaxBytes > clipdata.MaxTextBytes ||
		!now.Before(ready.Expires) || ready.Expires.After(now.Add(31*time.Second)) {
		return errors.New("invalid explicit source preparation")
	}
	defer func() {
		// This can only discard the same unconsumed ticket, never a pending
		// offer; an unknown publication result is not retried.
		cleanup, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = client.Call(cleanup, state, "POST", route, map[string]string{"action": "discard", "ticket": ready.Ticket})
	}()
	readctx, stop := context.WithDeadline(ctx, ready.Expires)
	defer stop()
	if readctx.Err() != nil {
		return errors.New("explicit source preparation expired")
	}
	type sample struct {
		data []byte
		err  error
	}
	received := make(chan sample, 1)
	// stdin is the source explicitly designated by the operator, not a native
	// clipboard reader. Cancellation returns even if that pipe is blocked.
	// CLI process exit closes its own stdin; do not close caller-owned readers.
	go func() {
		data, err := io.ReadAll(io.LimitReader(in, int64(ready.MaxBytes)+1))
		received <- sample{data, err}
	}()
	var text string
	select {
	case <-readctx.Done():
		return errors.New("explicit source preparation expired or cancelled")
	case got := <-received:
		if got.err != nil || len(got.data) > ready.MaxBytes || readctx.Err() != nil {
			return errors.New("could not read bounded explicit source text")
		}
		text = string(got.data)
		if _, err := clipdata.Describe("text", text); err != nil {
			return errors.New("invalid explicit source text")
		}
	}
	raw, err = client.Call(readctx, state, "POST", route, map[string]string{"action": "offer", "ticket": ready.Ticket, "text": text})
	if err != nil {
		return errors.New("explicit source not confirmed; do not replay automatically")
	}
	var receipt struct {
		State        string     `json:"state"`
		OfferID      string     `json:"offer_id,omitempty"`
		Expires      *time.Time `json:"expires,omitempty"`
		AutoDelivery string     `json:"auto_delivery,omitempty"`
	}
	if json.Unmarshal(raw, &receipt) != nil {
		return errors.New("invalid explicit source receipt; do not replay automatically")
	}
	switch receipt.State {
	case "skipped":
		if receipt.OfferID != "" || receipt.Expires != nil || receipt.AutoDelivery != "" {
			return errors.New("invalid explicit source receipt")
		}
	case "offered":
		if (deliver && receipt.AutoDelivery != "received" && receipt.AutoDelivery != "not_confirmed") || (!deliver && receipt.AutoDelivery != "") {
			return errors.New("invalid automatic delivery receipt; do not replay automatically")
		}
		if len(receipt.OfferID) < 26 || len(receipt.OfferID) > 128 || strings.ContainsFunc(receipt.OfferID, func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7') }) || receipt.Expires == nil ||
			!time.Now().Before(*receipt.Expires) || receipt.Expires.After(time.Now().Add(61*time.Second)) {
			return errors.New("invalid explicit source receipt; do not replay automatically")
		}
	default:
		return errors.New("invalid explicit source receipt; do not replay automatically")
	}
	return json.NewEncoder(out).Encode(receipt)
}
