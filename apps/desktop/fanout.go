package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keep a native one-dialog review readable. Larger sets remain available in
// the terminal; no partial selection or auto-expansion of saved groups.
const desktopFanoutLimit = 8

type FanoutPeer struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}
type FanoutReceipt struct {
	Peer  string `json:"peer"`
	State string `json:"state"`
	ID    string `json:"id,omitempty"`
}
type FanoutResult struct {
	State    string          `json:"state"`
	Receipts []FanoutReceipt `json:"receipts"`
}

func fanoutSafeLabel(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) })
}

func reviewedFanoutPeers(peers []FanoutPeer) ([]FanoutPeer, error) {
	if len(peers) < 2 || len(peers) > desktopFanoutLimit {
		return nil, errors.New("select between two and eight trusted devices")
	}
	out := append([]FanoutPeer(nil), peers...)
	aliases, pins := map[string]bool{}, map[string]bool{}
	for _, p := range out {
		if len(p.Name) > 100 || !fanoutSafeLabel(p.Name) || !validBookPin(p.Fingerprint) || strings.ToLower(p.Fingerprint) != p.Fingerprint || aliases[p.Name] || pins[p.Fingerprint] {
			return nil, errors.New("select distinct trusted device identities")
		}
		aliases[p.Name], pins[p.Fingerprint] = true, true
	}
	slices.SortFunc(out, func(a, b FanoutPeer) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (a *App) fanoutMatches(ctx context.Context, selected []FanoutPeer) bool {
	var listed []FanoutPeer
	if err := a.call(ctx, http.MethodGet, "peers", nil, &listed, requestOptions{expectStatus: http.StatusOK}); err != nil || len(listed) > 1024 {
		return false
	}
	pins := map[string]string{}
	for _, p := range listed {
		if _, duplicate := pins[p.Name]; duplicate {
			return false
		}
		pins[p.Name] = p.Fingerprint
	}
	for _, p := range selected {
		if pins[p.Name] != p.Fingerprint {
			return false
		}
	}
	return true
}

func fanoutSource(path, kind string) (os.FileInfo, error) {
	fail := errors.New("choose an existing local file or folder, not a link or filesystem root")
	if len(path) > 4096 || !fanoutSafeLabel(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`) {
		return nil, fail
	}
	before, err := os.Lstat(path)
	if err != nil || kind == "file" && !before.Mode().IsRegular() || kind == "folder" && !before.IsDir() {
		return nil, fail
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fail
	}
	defer f.Close()
	info, err := f.Stat()
	current, e := os.Lstat(path)
	if err != nil || e != nil || kind == "file" && (!info.Mode().IsRegular() || !current.Mode().IsRegular()) || kind == "folder" && (!info.IsDir() || !current.IsDir()) || info.Size() != current.Size() || !info.ModTime().Equal(current.ModTime()) {
		return nil, fail
	}
	return info, nil
}

func sameFanoutSource(before, after os.FileInfo) bool {
	return before != nil && after != nil && os.SameFile(before, after) && before.Mode().Type() == after.Mode().Type() && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func fanoutReviewMessage(path string, peers []FanoutPeer) string {
	var review strings.Builder
	fmt.Fprintf(&review, "Queue %s for each of these exact trusted devices?\n", strconv.QuoteToASCII(path))
	for _, p := range peers {
		fmt.Fprintf(&review, "\n%s\n%s\n", strconv.QuoteToASCII(p.Name), p.Fingerprint)
	}
	review.WriteString("\nThis queues separate jobs, not confirmed deliveries. The source remains a live path, not an immutable snapshot. Keep its contents in place until all transfers finish. Stop at the first uncertain receipt; never retry the batch automatically.")
	return review.String()
}

func (a *App) queueReviewedFanout(ctx context.Context, kind string, selected []FanoutPeer, choose func() (string, error), confirm func(string, []FanoutPeer) (bool, error)) (FanoutResult, error) {
	result := FanoutResult{State: "cancelled", Receipts: []FanoutReceipt{}}
	if kind != "file" && kind != "folder" {
		return result, errors.New("choose a file or folder")
	}
	peers, err := reviewedFanoutPeers(selected)
	if err != nil {
		return result, err
	}
	if !a.fanoutMu.TryLock() {
		return result, errors.New("another multi-device sharing review is open")
	}
	defer a.fanoutMu.Unlock()
	if !a.fanoutMatches(ctx, peers) {
		result.State = "stale"
		return result, nil
	}
	path, err := choose()
	if err != nil {
		return result, errors.New("could not choose a local source")
	}
	if path == "" {
		return result, nil
	}
	before, err := fanoutSource(path, kind)
	if err != nil {
		return result, err
	}
	yes, err := confirm(path, peers)
	if err != nil {
		return result, errors.New("could not confirm multi-device sharing")
	}
	if !yes {
		return result, nil
	}
	for _, p := range peers {
		result.Receipts = append(result.Receipts, FanoutReceipt{Peer: p.Name, State: "not_attempted"})
	}
	if !a.fanoutMatches(ctx, peers) {
		result.State = "stale"
		return result, nil
	}
	pins := map[string]string{}
	for _, p := range peers {
		pins[p.Name] = p.Fingerprint
	}
	result.State = "partial"
	for i, p := range peers {
		if ctx.Err() != nil {
			break
		}
		current, err := fanoutSource(path, kind)
		if err != nil || !sameFanoutSource(before, current) {
			result.State = "source_changed"
			break
		}
		review := map[string]any{"group": "", "members": pins, "ad_hoc": true}
		payload := map[string]any{"peer": p.Name, "target_fingerprint": p.Fingerprint, "paths": []string{path}, "group_review": review}
		var receipt struct {
			ID    string `json:"id"`
			Peer  string `json:"peer"`
			Pin   string `json:"target_fingerprint"`
			Kind  string `json:"kind"`
			State string `json:"status"`
		}
		result.Receipts[i].State = "unconfirmed"
		if err := a.call(ctx, http.MethodPost, "send", payload, &receipt, requestOptions{expectStatus: http.StatusAccepted}); err != nil || !validBookPin(receipt.ID) || strings.ToLower(receipt.ID) != receipt.ID || receipt.Peer != p.Name || receipt.Pin != p.Fingerprint || receipt.Kind != "file" || receipt.State != "queued" {
			return result, nil
		}
		result.Receipts[i].State = "queued"
		result.Receipts[i].ID = receipt.ID
	}
	for _, r := range result.Receipts {
		if r.State != "queued" {
			return result, nil
		}
	}
	result.State = "queued"
	return result, nil
}
