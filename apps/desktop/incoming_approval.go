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
	if !validIncomingHex(n.ID) || !validIncomingHex(n.Fingerprint) || !validIncomingHex(n.Digest) ||
		!strings.HasPrefix(n.TransferKey, n.Fingerprint+"-") || len(n.TransferKey) > 135 || n.Size < 0 || n.Expires.IsZero() ||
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

func (a *App) listDesktopIncoming(ctx context.Context) ([]desktopIncomingNotice, error) {
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodGet, "incoming", nil, &raw, requestOptions{replyLimit: 1 << 20, expectStatus: http.StatusOK}); err != nil || !utf8.Valid(raw) {
		return nil, errors.New("incoming requests unavailable; use a matching daemon")
	}
	var records []json.RawMessage
	if json.Unmarshal(raw, &records) != nil || records == nil || len(records) > 64 {
		return nil, errors.New("invalid incoming requests response")
	}
	out := make([]desktopIncomingNotice, 0, len(records))
	seen := map[string]bool{}
	for _, record := range records {
		var n desktopIncomingNotice
		fields, err := decodeObjectValue(record)
		if err != nil || json.Unmarshal(record, &n) != nil || !validDesktopIncoming(n) || seen[n.ID] {
			return nil, errors.New("invalid incoming requests response")
		}
		for _, k := range []string{"size", "preserve_times", "preserve_permissions"} {
			raw, ok := fields[k]
			if !ok || string(raw) == "null" {
				return nil, errors.New("invalid incoming requests response")
			}
		}
		seen[n.ID] = true
		out = append(out, n)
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
