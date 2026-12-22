package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"
)

var reviewedSendGroupName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

type ReviewedGroupMember struct {
	Name        string `json:"name"`
	Fingerprint string `json:"fingerprint"`
}

func canonicalGroupPin(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, e := hex.DecodeString(s)
	return e == nil
}
func checkedGroupMembers(members []ReviewedGroupMember) ([]ReviewedGroupMember, bool) {
	if len(members) == 0 || len(members) > 64 {
		return nil, false
	}
	out := append([]ReviewedGroupMember(nil), members...)
	seen := map[string]bool{}
	for _, m := range out {
		if m.Name == "" || len(m.Name) > 100 || !utf8.ValidString(m.Name) || !canonicalGroupPin(m.Fingerprint) || seen[m.Name] {
			return nil, false
		}
		seen[m.Name] = true
	}
	slices.SortFunc(out, func(a, b ReviewedGroupMember) int { return strings.Compare(a.Name, b.Name) })
	return out, true
}

// Resolve the current group only for display and comparison. This does not
// authorize a send, grant trust, or silently change a reviewed recipient set.
func ResolveReviewedSendGroup(ctx context.Context, state, group string) ([]ReviewedGroupMember, error) {
	if !reviewedSendGroupName.MatchString(group) {
		return nil, errors.New("invalid group name")
	}
	raw, err := Call(ctx, state, http.MethodGet, "peer-book?resolve="+url.QueryEscape(group), nil)
	var members []ReviewedGroupMember
	if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &members) != nil {
		return nil, errors.New("group membership unavailable")
	}
	out, ok := checkedGroupMembers(members)
	if !ok {
		return nil, errors.New("group membership unavailable")
	}
	return out, nil
}

// ListReviewablePeers returns paired identities, not discovery candidates.
func ListReviewablePeers(ctx context.Context, state string) ([]ReviewedGroupMember, error) {
	raw, err := Call(ctx, state, http.MethodGet, "peers", nil)
	var members []ReviewedGroupMember
	if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &members) != nil || members == nil {
		return nil, errors.New("paired identities unavailable")
	}
	if len(members) == 0 {
		return members, nil
	}
	out, ok := checkedGroupMembers(members)
	if !ok {
		return nil, errors.New("paired identities unavailable")
	}
	return out, nil
}

// The normal native path queue records metadata when enqueueing; it is not an
// immutable snapshot. Validate only the explicitly chosen local entry here.
func ValidateReviewedGroupSource(path string) error {
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || strings.ContainsAny(path, "\x00\r\n") || runtime.GOOS == "windows" && strings.HasPrefix(path, `\\`) {
		return errors.New("choose a clean absolute local file or directory, not a filesystem root")
	}
	st, err := os.Lstat(path)
	if err != nil || (!st.Mode().IsRegular() && !st.IsDir()) {
		return errors.New("choose an existing regular file or directory, not a symbolic link")
	}
	return nil
}

type ReviewedGroupQueueReceipt struct {
	Peer  string
	State string
	JobID string
}
type ReviewedGroupQueueResult struct {
	Preflight string
	Receipts  []ReviewedGroupQueueReceipt
}

const (
	GroupQueueNotAttempted = "not_attempted"
	GroupQueueUnconfirmed  = "unconfirmed"
	GroupQueueConfirmed    = "queued"
)

// QueueReviewedGroup uses only the exact recipient list reviewed in advance.
// There is no fallback to unguarded group or individual sends. Each enqueue
// is guarded atomically by a compatible daemon; the sequence is not atomic.
// Stop at the first absent or ambiguous receipt and never retry it automatically.
func QueueReviewedGroup(ctx context.Context, state, group, source string, members []ReviewedGroupMember) ReviewedGroupQueueResult {
	return queueReviewedRecipients(ctx, state, group, source, members, false)
}

// QueueReviewedPeers sends only individually selected paired pins without creating a group.
func QueueReviewedPeers(ctx context.Context, state, source string, members []ReviewedGroupMember) ReviewedGroupQueueResult {
	return queueReviewedRecipients(ctx, state, "", source, members, true)
}
func queueReviewedRecipients(ctx context.Context, state, group, source string, members []ReviewedGroupMember, adhoc bool) ReviewedGroupQueueResult {
	sorted, ok := checkedGroupMembers(members)
	out := ReviewedGroupQueueResult{Preflight: "invalid"}
	if !ok || adhoc && len(sorted) < 2 {
		return out
	}
	for _, m := range sorted {
		out.Receipts = append(out.Receipts, ReviewedGroupQueueReceipt{Peer: m.Name, State: GroupQueueNotAttempted})
	}
	if (!adhoc && !reviewedSendGroupName.MatchString(group)) || ValidateReviewedGroupSource(source) != nil {
		return out
	}
	if ctx.Err() != nil {
		out.Preflight = "cancelled"
		return out
	}
	var current []ReviewedGroupMember
	var err error
	if adhoc {
		seen := map[string]bool{}
		for _, m := range sorted {
			if seen[m.Fingerprint] {
				return out
			}
			seen[m.Fingerprint] = true
		}
		current, err = ListReviewablePeers(ctx, state)
		if err == nil {
			selected := map[string]bool{}
			for _, m := range sorted {
				selected[m.Name] = true
			}
			current = slices.DeleteFunc(current, func(m ReviewedGroupMember) bool { return !selected[m.Name] })
		}
	} else {
		current, err = ResolveReviewedSendGroup(ctx, state, group)
	}
	if err != nil {
		out.Preflight = "unavailable"
		return out
	}
	if !slices.Equal(current, sorted) {
		out.Preflight = "stale"
		return out
	}
	pins := map[string]string{}
	for _, m := range sorted {
		pins[m.Name] = m.Fingerprint
	}
	out.Preflight = "matched"
	for i, m := range sorted {
		if ctx.Err() != nil {
			break
		}
		// The daemon checks group_review again under its queue lock; another local
		// client may change membership after the read-only comparison above.
		review := map[string]any{"group": group, "members": pins}
		if adhoc {
			review["ad_hoc"] = true
		}
		payload := map[string]any{"peer": m.Name, "target_fingerprint": m.Fingerprint, "paths": []string{source}, "group_review": review}
		raw, _, status, err := callWithReplyHeaders(ctx, state, http.MethodPost, "send", payload, 8<<20, nil)
		receipt := &out.Receipts[i]
		receipt.State = GroupQueueUnconfirmed
		var got struct {
			ID, Peer, Kind, Status string
			Pin                    string `json:"target_fingerprint"`
		}
		if err != nil || status != http.StatusAccepted || !utf8.Valid(raw) || json.Unmarshal(raw, &got) != nil || !canonicalGroupPin(got.ID) || got.Peer != m.Name || got.Pin != m.Fingerprint || got.Kind != "file" || got.Status != "queued" {
			break
		}
		receipt.State, receipt.JobID = GroupQueueConfirmed, got.ID
	}
	return out
}
