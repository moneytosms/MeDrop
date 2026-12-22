package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"deviceshare/internal/client"
	clipdata "deviceshare/internal/clipboard"
)

const clipSourceReceiveUsage = "usage: clip auto receive-source status | enable PAIRED_SENDER FULL_FINGERPRINT text | pause PAIRED_SENDER FULL_FINGERPRINT | read GENERATION | clear GENERATION (one latest volatile app inbox; no OS clipboard writes; off on restart)"

type sourceReceiveItem struct {
	Generation string    `json:"generation"`
	Received   time.Time `json:"received"`
	Expires    time.Time `json:"expires"`
	clipdata.Metadata
}
type sourceReceiveStatus struct {
	Enabled     *bool              `json:"enabled"`
	Peer        string             `json:"peer,omitempty"`
	Fingerprint string             `json:"fingerprint,omitempty"`
	Format      string             `json:"format,omitempty"`
	Runtime     string             `json:"runtime"`
	Current     *sourceReceiveItem `json:"current,omitempty"`
}

func (v sourceReceiveStatus) valid() bool {
	if v.Enabled == nil || v.Runtime != "volatile_application_inbox" {
		return false
	}
	if !*v.Enabled {
		return v.Peer == "" && v.Fingerprint == "" && v.Format == "" && v.Current == nil
	}
	if strings.TrimSpace(v.Peer) == "" || !validSourceKey(v.Fingerprint) || v.Format != "text" {
		return false
	}
	if c := v.Current; c != nil {
		return validSourceKey(c.Generation) && validSourceKey(c.Digest) && c.Format == "text" && c.Size > 0 && c.Size <= clipdata.MaxTextBytes && !c.Received.IsZero() && c.Expires.After(c.Received) && c.Expires.Sub(c.Received) <= 61*time.Second
	}
	return true
}

func runClipSourceReceive(ctx context.Context, state string, args []string, out io.Writer) error {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	q := map[string]string{"action": action}
	switch action {
	case "status":
		if len(args) > 1 {
			return errors.New(clipSourceReceiveUsage)
		}
	case "enable", "pause":
		if (action == "enable" && (len(args) != 4 || args[3] != "text")) || (action == "pause" && len(args) != 3) || len(args) < 3 || strings.TrimSpace(args[1]) == "" || !validSourceKey(strings.ToLower(args[2])) {
			return errors.New(clipSourceReceiveUsage)
		}
		q["peer"], q["fingerprint"] = args[1], strings.ToLower(args[2])
		if action == "enable" {
			q["format"] = "text"
		}
	case "read", "clear":
		if len(args) != 2 || !validSourceKey(args[1]) {
			return errors.New(clipSourceReceiveUsage)
		}
		q["generation"] = args[1]
	default:
		return errors.New(clipSourceReceiveUsage)
	}
	raw, err := client.Call(ctx, state, "POST", "clipboard/auto/receive-source", q)
	if err != nil {
		return errors.New("source receive action unavailable or changed; check status and exact selection")
	}
	if action == "read" {
		var v struct {
			State      string    `json:"state"`
			Generation string    `json:"generation"`
			Text       string    `json:"text"`
			Expires    time.Time `json:"expires"`
			clipdata.Metadata
		}
		if json.Unmarshal(raw, &v) != nil || v.State != "received" || v.Generation != q["generation"] || v.Format != "text" || !v.Metadata.Verify(v.Text) || !time.Now().Before(v.Expires) || v.Expires.After(time.Now().Add(61*time.Second)) {
			return errors.New("invalid or expired source inbox receipt")
		}
		// Always encode text as a JSON string. Never write it to the OS clipboard,
		// execute it, or print unescaped terminal control sequences.
		return json.NewEncoder(out).Encode(v)
	}
	var v sourceReceiveStatus
	if json.Unmarshal(raw, &v) != nil || !v.valid() {
		return errors.New("invalid source receive status")
	}
	if action == "enable" && (!*v.Enabled || v.Peer != q["peer"] || v.Fingerprint != q["fingerprint"]) || action == "pause" && *v.Enabled || action == "clear" && v.Current != nil {
		return errors.New("source receive change not confirmed")
	}
	return json.NewEncoder(out).Encode(v)
}
