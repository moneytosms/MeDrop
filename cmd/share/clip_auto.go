package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"

	"deviceshare/internal/client"
)

const clipAutoUsage = "usage: clip auto status|pause|resume|clear | clip auto select PAIRED_PEER FULL_FINGERPRINT | clip auto offer-source|deliver-source PAIRED_PEER FULL_FINGERPRINT - | clip auto receive-source [status|enable|pause|read|clear]"

func runClipAuto(ctx context.Context, state string, machine bool, args []string, out io.Writer) error {
	action := "status"
	if len(args) > 0 {
		action = args[0]
	}
	if action == "offer-source" || action == "deliver-source" {
		return runClipAutoSource(ctx, state, args, os.Stdin, out)
	}
	if action == "receive-source" {
		return runClipSourceReceive(ctx, state, args[1:], out)
	}
	payload := map[string]string{"action": action}
	switch action {
	case "status", "pause", "resume", "clear":
		if len(args) > 1 {
			return errors.New(clipAutoUsage)
		}
	case "select":
		if len(args) != 3 || strings.TrimSpace(args[1]) == "" || len(args[2]) != 64 {
			return errors.New(clipAutoUsage)
		}
		if _, err := hex.DecodeString(args[2]); err != nil {
			return errors.New("select requires the full paired fingerprint")
		}
		payload["peer"], payload["fingerprint"] = args[1], strings.ToLower(args[2])
	default:
		return errors.New(clipAutoUsage)
	}
	raw, err := client.Call(ctx, state, "POST", "clipboard/auto", payload)
	if err != nil {
		return err
	}
	var receipt struct {
		Runtime string `json:"runtime"`
	}
	if err := json.Unmarshal(raw, &receipt); err != nil || receipt.Runtime == "" {
		return errors.New("invalid clipboard auto-sync status")
	}
	// Keep runtime visible even with a selected peer and resume preference.
	enc := json.NewEncoder(out)
	if !machine {
		enc.SetIndent("", "  ")
	}
	return enc.Encode(raw)
}
