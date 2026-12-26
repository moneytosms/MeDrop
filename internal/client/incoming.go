package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// IncomingNotice is immutable metadata for one native receive item. A local
// review decides only its exact ID; no bytes have been accepted while pending.
type IncomingNotice struct {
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

func validIncomingID(id string) bool {
	if len(id) != 64 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}
func validIncomingNotice(n IncomingNotice) bool {
	// A LocalSend sender has no verified identity, and may not announce a digest.
	known := validIncomingID(n.Fingerprint) && validIncomingID(n.Digest) && strings.HasPrefix(n.TransferKey, n.Fingerprint+"-")
	localSend := n.Fingerprint == "" && (n.Digest == "" || validIncomingID(n.Digest)) && strings.HasPrefix(n.TransferKey, "localsend-")
	if !validIncomingID(n.ID) || !known && !localSend || len(n.TransferKey) > 135 || n.Size < 0 || n.Expires.IsZero() ||
		n.Peer == "" || len(n.Peer) > 100 || n.Name == "" || len(n.Name) > 240 || len(n.Relative) > 1024 || len(n.ReceivingDirectory) > 4096 || len(n.Mtime) > 32 || len(n.Mode) > 8 {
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
	switch n.ConflictPolicy {
	case "reject", "skip", "rename", "replace", "compare":
	default:
		return false
	}
	return true
}

const incomingListLimit = 64

// ListIncoming returns the requests that can be shown, up to its limit. A bad
// one must not hide the others.
func ListIncoming(ctx context.Context, state string) ([]IncomingNotice, error) {
	raw, _, code, e := callWithReplyHeaders(ctx, state, http.MethodGet, "incoming", nil, 1<<20, nil)
	var records []json.RawMessage
	if e != nil || code != http.StatusOK || !utf8.Valid(raw) || json.Unmarshal(raw, &records) != nil || records == nil {
		return nil, errors.New("incoming requests unavailable")
	}
	notices := []IncomingNotice{}
	ids := make(map[string]bool)
	for _, record := range records {
		var n IncomingNotice
		if json.Unmarshal(record, &n) != nil || !validIncomingNotice(n) || ids[n.ID] {
			continue
		}
		ids[n.ID] = true
		if notices = append(notices, n); len(notices) == incomingListLimit {
			break
		}
	}
	if len(notices) == 0 && len(records) != 0 {
		return nil, errors.New("invalid incoming requests receipt")
	}
	return notices, nil
}

func DecideIncoming(ctx context.Context, state string, notice IncomingNotice, action string) error {
	if !validIncomingNotice(notice) || !time.Now().Before(notice.Expires) {
		return errors.New("incoming request expired or invalid")
	}
	want := ""
	switch action {
	case "approve":
		if notice.State == "pending" {
			want = "approved"
		}
	case "decline":
		if notice.State == "pending" || notice.State == "approved" {
			want = "declined"
		}
	}
	if want == "" {
		return errors.New("incoming decision not available")
	}
	raw, _, code, e := callWithReplyHeaders(ctx, state, http.MethodPost, "incoming/decision", map[string]string{"id": notice.ID, "action": action}, 4096, nil)
	var response struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if e != nil || code != http.StatusOK || json.Unmarshal(raw, &response) != nil || response.ID != notice.ID || response.State != want {
		return errors.New("incoming decision unconfirmed; reload requests before retrying")
	}
	return nil
}
