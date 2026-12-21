package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

const clipboardFileRequests = "clipboard/file-requests"

type clipboardRequestTicket struct {
	Token   string    `json:"token"`
	Expires time.Time `json:"expires"`
}

// ClipboardRequestDraft never serializes the pin or request capability.
type ClipboardRequestDraft struct {
	ClipboardFileRefPull
	Expires   time.Time `json:"expires,omitempty"`
	ticket    *clipboardRequestTicket
	peer, pin string
}

func validRequestID(id string) bool {
	return len(id) >= 26 && len(id) <= 64 && !strings.ContainsFunc(id, func(ch rune) bool { return !(ch >= 'A' && ch <= 'Z' || ch >= '2' && ch <= '7') })
}

// PrepareClipboardRequest consumes the current one-time offer. It accepts
// normal text as well, and never sends a notice by itself.
func PrepareClipboardRequest(ctx context.Context, state, peer string) (ClipboardRequestDraft, error) {
	var out ClipboardRequestDraft
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return out, errors.New("could not verify the selected paired device")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "clipboard/pull", map[string]any{"peer": peer, "target_fingerprint": pin, "accept_file_ref": true, "requestable_file_ref": true}, clipboard.MaxTextBytes*6+1024)
	if err != nil {
		return out, errors.New("clipboard offer unavailable")
	}
	var reply struct {
		ClipboardFileRefPull
		Request *clipboardRequestTicket `json:"file_request,omitempty"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(raw) || decoder.Decode(&reply) != nil {
		return out, errors.New("invalid clipboard offer response")
	}
	out.ClipboardFileRefPull = reply.ClipboardFileRefPull
	if reply.FileRef == nil {
		if reply.Request != nil || !reply.Metadata.Verify(reply.Text) {
			return ClipboardRequestDraft{}, errors.New("invalid clipboard text offer")
		}
		return out, nil
	}
	meta, err := fileRefMetadata(*reply.FileRef)
	if err != nil || meta != reply.Metadata || reply.Text != "" {
		return ClipboardRequestDraft{}, errors.New("invalid clipboard file reference")
	}
	if reply.Request != nil {
		if !validRequestID(reply.Request.Token) || reply.Request.Expires.IsZero() {
			return ClipboardRequestDraft{}, errors.New("invalid file request ticket")
		}
		out.Expires, out.ticket, out.peer, out.pin = reply.Request.Expires, reply.Request, peer, pin
	}
	return out, nil
}

func NotifyClipboardRequest(ctx context.Context, state string, draft ClipboardRequestDraft) error {
	if draft.ticket == nil || !time.Now().Before(draft.ticket.Expires) {
		return errors.New("file request ticket unavailable or expired")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, clipboardFileRequests, map[string]string{"peer": draft.peer, "target_fingerprint": draft.pin, "token": draft.ticket.Token}, 2048)
	var v struct {
		Requested bool `json:"requested"`
	}
	if err != nil || json.Unmarshal(raw, &v) != nil || !v.Requested {
		return errors.New("could not confirm the sender was notified")
	}
	return nil
}

type ClipboardRequestNotice struct {
	ID      string           `json:"id"`
	Peer    string           `json:"peer"`
	FileRef ClipboardFileRef `json:"file_ref"`
	Expires time.Time        `json:"expires"`
}

func ClipboardRequestNotices(ctx context.Context, state string) ([]ClipboardRequestNotice, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, clipboardFileRequests, nil, 4096)
	var notices []ClipboardRequestNotice
	if err != nil || !utf8.Valid(raw) || json.Unmarshal(raw, &notices) != nil || notices == nil || len(notices) > 1 {
		return nil, errors.New("could not read file request notices")
	}
	for _, n := range notices {
		if _, err := fileRefMetadata(n.FileRef); err != nil || !validRequestID(n.ID) || n.Peer == "" || len(n.Peer) > 100 || n.Expires.IsZero() {
			return nil, errors.New("invalid file request notice")
		}
	}
	return notices, nil
}

func DismissClipboardRequest(ctx context.Context, state, id string) error {
	if !validRequestID(id) {
		return errors.New("choose a notice ID from clip requests list")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodDelete, clipboardFileRequests, map[string]string{"id": id}, 2048)
	var v struct {
		Dismissed bool `json:"dismissed"`
	}
	if err != nil || json.Unmarshal(raw, &v) != nil || !v.Dismissed {
		return errors.New("could not confirm notice dismissal")
	}
	return nil
}
