package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

type ArchivedInboxReceipt struct {
	Key      string    `json:"transfer_key"`
	Digest   string    `json:"digest"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Sender   string    `json:"sender"`
	Size     int64     `json:"size"`
	Received time.Time `json:"received"`
}

func ArchivedInboxReceipts(ctx context.Context, state string) ([]ArchivedInboxReceipt, error) {
	raw, err := Call(ctx, state, http.MethodGet, "inbox/archived", nil)
	if err != nil {
		return nil, errors.New("archived inbox unavailable")
	}
	var rows []ArchivedInboxReceipt
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 10000 {
		return nil, errors.New("invalid archived inbox reply")
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if !inboxDismissKey.MatchString(row.Key) || !inboxDismissDigest.MatchString(row.Digest) || row.Size < 0 || seen[row.Key] {
			return nil, errors.New("invalid or ambiguous archived receipt")
		}
		seen[row.Key] = true
	}
	return rows, nil
}

// RestoreInbox restores only a record's visibility, not saved bytes.
func RestoreInbox(ctx context.Context, state, key, digest string) error {
	if !inboxDismissKey.MatchString(key) || !inboxDismissDigest.MatchString(digest) {
		return errors.New("use the exact transfer key and full lowercase digest from the archived inbox")
	}
	body := struct {
		Key    string `json:"transfer_key"`
		Digest string `json:"expected_digest"`
	}{key, digest}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "inbox/restore", body, 1024)
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, raw) != nil || compact.String() != `{"restored":true}` {
		return errors.New("could not confirm visibility restoration; refresh the inbox")
	}
	return nil
}
