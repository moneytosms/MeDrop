package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"deviceshare/internal/client"
)

const reviewedReceiveFolderUsage = "usage: config receive-folder PEER (--set ABSOLUTE_DIR | --clear)"

type receiveFolderRecord struct {
	Dir *string `json:"receiving_dir"`
	Pin string  `json:"peer_fingerprint"`
}

type receiveFolderSnapshot struct {
	PerPeer map[string]*receiveFolderRecord `json:"per_peer"`
}

func runReviewedReceiveFolder(ctx context.Context, state string, machine, interactive bool, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		_, err := fmt.Fprintln(out, reviewedReceiveFolderUsage)
		return err
	}
	if len(args) < 2 || len(args[0]) > 100 || strings.TrimSpace(args[0]) != args[0] ||
		args[0] == "" || strings.HasPrefix(args[0], "-") || !receiveFolderSafeText(args[0]) {
		return errors.New(reviewedReceiveFolderUsage)
	}
	alias, dest := args[0], ""
	switch {
	case len(args) == 2 && args[1] == "--clear":
	case len(args) == 3 && args[1] == "--set" && args[2] != "" && validReviewedFolderPath(args[2]):
		dest = args[2]
	default:
		return errors.New(reviewedReceiveFolderUsage)
	}
	if machine || !interactive {
		return errors.New("reviewed receiving changes require an interactive terminal and do not accept --json")
	}

	pin, previous, previousPin, err := readReviewedReceiveFolder(ctx, state, alias)
	if err != nil {
		return err
	}
	if previous == dest && (dest == "" || previousPin == pin) {
		_, err := fmt.Fprintln(out, "No change needed. Nothing was written.")
		return err
	}
	showPath := func(path string) string {
		if path == "" {
			return "use receiving defaults"
		}
		return strconv.QuoteToASCII(path)
	}
	if previous == dest {
		if _, err := fmt.Fprintln(out, "Bind this existing folder to the reviewed device."); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(out, "Device: %s\nFingerprint: %s\nFrom: %s\nTo: %s\nExisting files will not be moved. Save? [y/N] ",
		strconv.QuoteToASCII(alias), pin, showPath(previous), showPath(dest)); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(in, 16)).ReadString('\n')
	if err != nil || line != "y\n" && line != "y\r\n" || ctx.Err() != nil {
		_, err = fmt.Fprintln(out, "Canceled. Nothing was written.")
		return err
	}

	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	patch := map[string]any{"per_peer": map[string]any{alias: map[string]string{
		"expected_peer_fingerprint": pin, "expected_receiving_dir": previous, "receiving_dir": dest,
	}}}
	raw, err := client.Call(c, state, http.MethodPost, "config", patch)
	var result receiveFolderSnapshot
	if err != nil || json.Unmarshal(raw, &result) != nil || result.PerPeer == nil {
		return errors.New("receiving folder change not confirmed; check current settings before retrying")
	}
	value, exists := result.PerPeer[alias]
	switch {
	case dest == "" && !exists:
		_, err = fmt.Fprintln(out, "Receiving override removed. This device uses receiving defaults.")
	case dest != "" && exists && value != nil && value.Dir != nil && *value.Dir == dest && value.Pin == pin:
		_, err = fmt.Fprintln(out, "Receiving folder saved for the reviewed device.")
	default:
		return errors.New("receiving folder change not confirmed; check current settings before retrying")
	}
	return err
}

func readReviewedReceiveFolder(ctx context.Context, state, alias string) (pin, previous, previousPin string, err error) {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	unavailable := errors.New("could not verify the paired device and its current receiving folder")
	var cfg receiveFolderSnapshot
	raw, err := client.Call(c, state, http.MethodGet, "config", nil)
	if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.PerPeer == nil {
		return "", "", "", unavailable
	}
	var peers []struct {
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	raw, err = client.Call(c, state, http.MethodGet, "peers", nil)
	if err != nil || json.Unmarshal(raw, &peers) != nil || peers == nil {
		return "", "", "", unavailable
	}
	for _, p := range peers {
		if p.Name != alias {
			continue
		}
		if pin != "" || len(p.Fingerprint) != 64 || p.Fingerprint != strings.ToLower(p.Fingerprint) {
			return "", "", "", unavailable
		}
		if _, err := hex.DecodeString(p.Fingerprint); err != nil {
			return "", "", "", unavailable
		}
		pin = p.Fingerprint
	}
	if pin == "" {
		return "", "", "", unavailable
	}
	if old, exists := cfg.PerPeer[alias]; exists {
		if old == nil || old.Dir == nil || !validReviewedFolderPath(*old.Dir) || old.Pin != "" && old.Pin != pin {
			return "", "", "", unavailable
		}
		previous, previousPin = *old.Dir, old.Pin
	}
	return pin, previous, previousPin, nil
}

func receiveFolderSafeText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
	})
}

func validReviewedFolderPath(path string) bool {
	return len(path) <= 4096 && receiveFolderSafeText(path) && filepath.IsAbs(path) && filepath.Clean(path) == path
}
