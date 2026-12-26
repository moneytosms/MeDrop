package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type desktopIncomingNotice struct {
	ID                  string    `json:"id"`
	Peer                string    `json:"peer"`
	Fingerprint         string    `json:"fingerprint"`
	TransferKey         string    `json:"transfer_key"`
	Name                string    `json:"name"`
	Relative            string    `json:"relative,omitempty"`
	Kind                string    `json:"kind"`
	Digest              string    `json:"sha256"`
	Size                int64     `json:"size"`
	Mtime               string    `json:"mtime,omitempty"`
	Mode                string    `json:"mode,omitempty"`
	ConflictPolicy      string    `json:"conflict_policy"`
	ReceivingDirectory  string    `json:"receiving_directory,omitempty"`
	PreserveTimes       bool      `json:"preserve_times"`
	PreservePermissions bool      `json:"preserve_permissions"`
	State               string    `json:"state"`
	Expires             time.Time `json:"expires"`
}

// Only display-safe, exact metadata crosses the WebView boundary. Byte count
// is decimal text so JavaScript cannot round large integers.
type DesktopIncomingView struct {
	ID                  string    `json:"id"`
	Peer                string    `json:"peer"`
	Fingerprint         string    `json:"fingerprint"`
	Name                string    `json:"name"`
	Relative            string    `json:"relative"`
	Kind                string    `json:"kind"`
	Digest              string    `json:"sha256"`
	Size                string    `json:"size_bytes"`
	Mtime               string    `json:"mtime"`
	Mode                string    `json:"mode"`
	ConflictPolicy      string    `json:"conflict_policy"`
	ReceivingDirectory  string    `json:"receiving_directory"`
	PreserveTimes       bool      `json:"preserve_times"`
	PreservePermissions bool      `json:"preserve_permissions"`
	State               string    `json:"state"`
	Expires             time.Time `json:"expires"`
}

func validIncomingHex(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
func validDesktopIncoming(n desktopIncomingNotice) bool {
	// A LocalSend sender has no verified identity.
	known := validIncomingHex(n.Fingerprint) && strings.HasPrefix(n.TransferKey, n.Fingerprint+"-")
	localSend := n.Fingerprint == "" && strings.HasPrefix(n.TransferKey, "localsend-")
	if !validIncomingHex(n.ID) || n.Digest != "" && !validIncomingHex(n.Digest) ||
		!known && !localSend || len(n.TransferKey) > 135 || n.Size < 0 || n.Expires.IsZero() ||
		n.Peer == "" || len(n.Peer) > 100 || n.Name == "" || len(n.Name) > 240 || len(n.Relative) > 1024 || len(n.ReceivingDirectory) > 4096 ||
		len(n.Mtime) > 32 || len(n.Mode) > 8 || !conflictPolicies[n.ConflictPolicy] {
		return false
	}
	for _, s := range []string{n.Peer, n.TransferKey, n.Name, n.Relative, n.ReceivingDirectory, n.Mtime, n.Mode} {
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return false
		}
	}
	switch n.Kind {
	case "file", "text", "url", "clipboard":
	default:
		return false
	}
	switch n.State {
	case "pending", "approved", "declined":
	default:
		return false
	}
	return true
}

const desktopIncomingLimit = 64

// listDesktopIncoming returns the requests that can be shown, up to its limit.
// A bad one must not hide the others.
func (a *App) listDesktopIncoming(ctx context.Context) ([]desktopIncomingNotice, error) {
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodGet, "incoming", nil, &raw, requestOptions{replyLimit: 1 << 20, expectStatus: http.StatusOK}); err != nil || !utf8.Valid(raw) {
		return nil, errors.New("incoming requests unavailable; use a matching daemon")
	}
	var records []json.RawMessage
	if json.Unmarshal(raw, &records) != nil || records == nil {
		return nil, errors.New("invalid incoming requests response")
	}
	out := []desktopIncomingNotice{}
	seen := map[string]bool{}
next:
	for _, record := range records {
		var n desktopIncomingNotice
		fields, err := decodeObjectValue(record)
		if err != nil || json.Unmarshal(record, &n) != nil || !validDesktopIncoming(n) || seen[n.ID] {
			continue
		}
		for _, k := range []string{"size", "preserve_times", "preserve_permissions"} {
			raw, ok := fields[k]
			if !ok || string(raw) == "null" {
				continue next
			}
		}
		seen[n.ID] = true
		if out = append(out, n); len(out) == desktopIncomingLimit {
			break
		}
	}
	if len(out) == 0 && len(records) != 0 {
		return nil, errors.New("invalid incoming requests response")
	}
	return out, nil
}
func displayIncomingLiteral(s string) string {
	if s == "" {
		return "Not specified"
	}
	return strconv.QuoteToASCII(s)
}
func (n desktopIncomingNotice) view() DesktopIncomingView {
	dir := displayIncomingLiteral(n.ReceivingDirectory)
	if n.ReceivingDirectory == "" {
		dir = "Private inbox"
	}
	return DesktopIncomingView{
		ID: n.ID, Peer: displayIncomingLiteral(n.Peer), Fingerprint: n.Fingerprint, Name: displayIncomingLiteral(n.Name),
		Relative: displayIncomingLiteral(n.Relative), Kind: n.Kind, Digest: n.Digest, Size: strconv.FormatInt(n.Size, 10),
		Mtime: displayIncomingLiteral(n.Mtime), Mode: displayIncomingLiteral(n.Mode), ConflictPolicy: n.ConflictPolicy,
		ReceivingDirectory: dir, PreserveTimes: n.PreserveTimes, PreservePermissions: n.PreservePermissions, State: n.State, Expires: n.Expires,
	}
}
func (a *App) IncomingRequests() ([]DesktopIncomingView, error) {
	notices, err := a.listDesktopIncoming(context.Background())
	if err != nil {
		return nil, err
	}
	result := make([]DesktopIncomingView, 0, len(notices))
	for _, n := range notices {
		result = append(result, n.view())
	}
	return result, nil
}
func (n desktopIncomingNotice) confirmation(action string) string {
	v := n.view()
	extra := "Approval permits the sender to transfer this exact item. It does not mean the item was received."
	if n.ConflictPolicy == "replace" && action == "approve" {
		extra += " The configured Replace policy can overwrite an existing destination file."
	}
	if action == "decline" {
		extra = "Decline this exact request? This does not undo a completed file."
	}
	return fmt.Sprintf("%s\n\nSender: %s\nFull fingerprint: %s\nItem: %s\nRelative path: %s\nKind: %s\nSize: %s bytes\nSHA-256: %s\nDestination: %s\nConflict policy: %s\nPreserve modification times: %t (%s)\nPreserve permissions: %t (%s)\nRequest expires: %s", extra, v.Peer, v.Fingerprint, v.Name, v.Relative, v.Kind, v.Size, v.Digest, v.ReceivingDirectory, v.ConflictPolicy, v.PreserveTimes, v.Mtime, v.PreservePermissions, v.Mode, v.Expires.Format(time.RFC3339))
}
func (a *App) decideDesktopIncoming(ctx context.Context, id, action string, confirm func(desktopIncomingNotice) (bool, error)) (bool, error) {
	if !validIncomingHex(id) || (action != "approve" && action != "decline") {
		return false, errors.New("invalid incoming decision")
	}
	if !a.approvalMu.TryLock() {
		return false, errors.New("another incoming request is being reviewed")
	}
	defer a.approvalMu.Unlock()
	find := func() (desktopIncomingNotice, error) {
		rows, err := a.listDesktopIncoming(ctx)
		if err != nil {
			return desktopIncomingNotice{}, err
		}
		for _, n := range rows {
			if n.ID == id && time.Now().Before(n.Expires) && (n.State == "pending" || (action == "decline" && n.State == "approved")) {
				return n, nil
			}
		}
		return desktopIncomingNotice{}, errors.New("incoming request expired or changed; reload requests")
	}
	before, err := find()
	if err != nil {
		return false, err
	}
	ok, err := confirm(before)
	if err != nil {
		return false, errors.New("could not confirm incoming decision")
	}
	if !ok {
		return false, nil
	}
	after, err := find()
	if err != nil || !sameDesktopIncoming(after, before) || ctx.Err() != nil {
		return false, errors.New("incoming request changed; reload requests")
	}
	want := "approved"
	if action == "decline" {
		want = "declined"
	}
	var receipt struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if err := a.call(ctx, http.MethodPost, "incoming/decision", map[string]string{"id": id, "action": action}, &receipt, requestOptions{replyLimit: 4096, expectStatus: http.StatusOK}); err != nil || receipt.ID != id || receipt.State != want {
		return false, errors.New("incoming decision unconfirmed; reload requests before retrying")
	}
	return true, nil
}

func sameDesktopIncoming(a, b desktopIncomingNotice) bool {
	if !a.Expires.Equal(b.Expires) {
		return false
	}
	a.Expires = time.Time{}
	b.Expires = time.Time{}
	return a == b
}

// Exact per-device approval policy. Keep required booleans nullable on the
// wire so an omitted field cannot be mistaken for automatic acceptance.
type DesktopIncomingPeerPolicy struct {
	DisplayPeer     string `json:"display_peer,omitempty"`
	Peer            string `json:"peer"`
	Fingerprint     string `json:"fingerprint"`
	Mode            string `json:"mode"`
	RequireApproval *bool  `json:"require_approval"`
}
type DesktopIncomingPolicy struct {
	Revision               string                      `json:"revision"`
	DefaultRequireApproval *bool                       `json:"default_require_approval"`
	Peers                  []DesktopIncomingPeerPolicy `json:"peers"`
}

func validApprovalMode(mode string) bool {
	return mode == "inherit" || mode == "manual" || mode == "automatic"
}
func effectiveApproval(mode string, defaultValue bool) bool {
	return mode == "manual" || mode == "inherit" && defaultValue
}
func (a *App) incomingPolicy(ctx context.Context) (DesktopIncomingPolicy, error) {
	var p DesktopIncomingPolicy
	if err := a.call(ctx, http.MethodGet, "incoming/policy", nil, &p, requestOptions{replyLimit: 1 << 20, expectStatus: http.StatusOK}); err != nil ||
		!validIncomingHex(p.Revision) || p.DefaultRequireApproval == nil || p.Peers == nil || len(p.Peers) > 1024 {
		return DesktopIncomingPolicy{}, errors.New("incoming approval policy unavailable; use a matching daemon")
	}
	seen := map[string]bool{}
	for i, entry := range p.Peers {
		if !validPeerName(entry.Peer) || seen[entry.Peer] || !validIncomingHex(entry.Fingerprint) || !validApprovalMode(entry.Mode) ||
			entry.RequireApproval == nil || *entry.RequireApproval != effectiveApproval(entry.Mode, *p.DefaultRequireApproval) {
			return DesktopIncomingPolicy{}, errors.New("invalid incoming approval policy response")
		}
		seen[entry.Peer] = true
		p.Peers[i].DisplayPeer = strconv.QuoteToASCII(entry.Peer)
	}
	return p, nil
}
func (a *App) IncomingPolicy() (DesktopIncomingPolicy, error) {
	return a.incomingPolicy(context.Background())
}
func policyModeText(v bool) string {
	if v {
		return "Manual approval required"
	}
	return "Automatic acceptance of permitted trusted items"
}
func (a *App) reviewIncomingPolicy(ctx context.Context, peer, pin, revision, expected, mode string, confirm func(bool, bool) (bool, error)) (bool, error) {
	if !validPeerName(peer) || !validIncomingHex(pin) || !validIncomingHex(revision) || !validApprovalMode(expected) || !validApprovalMode(mode) || expected == mode {
		return false, errors.New("select a changed policy for an exact trusted device")
	}
	if !a.approvalMu.TryLock() {
		return false, errors.New("another item is being reviewed")
	}
	defer a.approvalMu.Unlock()
	check := func() (bool, bool, error) {
		p, err := a.incomingPolicy(ctx)
		if err != nil || p.Revision != revision {
			return false, false, errors.New("incoming policy changed; reload before reviewing")
		}
		for _, row := range p.Peers {
			if row.Peer == peer && row.Fingerprint == pin && row.Mode == expected {
				return *row.RequireApproval, effectiveApproval(mode, *p.DefaultRequireApproval), nil
			}
		}
		return false, false, errors.New("trusted device or policy changed; reload")
	}
	old, newValue, err := check()
	if err != nil {
		return false, err
	}
	ok, err := confirm(old, newValue)
	if err != nil {
		return false, errors.New("could not confirm incoming approval policy")
	}
	if !ok {
		return false, nil
	}
	oldNow, newNow, err := check()
	if err != nil || oldNow != old || newNow != newValue || ctx.Err() != nil {
		return false, errors.New("incoming policy changed; reload")
	}
	var receipt struct {
		Revision string `json:"revision"`
		DesktopIncomingPeerPolicy
	}
	fields := map[string]string{"peer": peer, "fingerprint": pin, "revision": revision, "expected_mode": expected, "mode": mode}
	if err := a.call(ctx, http.MethodPost, "incoming/policy", fields, &receipt, requestOptions{replyLimit: 4096, expectStatus: http.StatusOK}); err != nil ||
		receipt.Revision == revision || !validIncomingHex(receipt.Revision) || receipt.Peer != peer || receipt.Fingerprint != pin ||
		receipt.Mode != mode || receipt.RequireApproval == nil || *receipt.RequireApproval != newValue {
		return false, errors.New("incoming approval policy unconfirmed; reload before retrying")
	}
	return true, nil
}
