package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Archived receipts never contain a saved path or payload. Byte counts remain
// decimal strings at the WebView boundary to avoid integer rounding.
type desktopArchivedReceipt struct {
	Key      string    `json:"transfer_key"`
	Digest   string    `json:"digest"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Sender   string    `json:"sender"`
	Size     int64     `json:"size"`
	Received time.Time `json:"received"`
}

type DesktopArchivedReceiptView struct {
	Key      string `json:"transfer_key"`
	Digest   string `json:"digest"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Sender   string `json:"sender"`
	Size     string `json:"size_bytes"`
	Received string `json:"received"`
}

func (r desktopArchivedReceipt) valid() bool {
	if !desktopDismissKey.MatchString(r.Key) || !desktopDismissDigest.MatchString(r.Digest) || r.Size < 0 || r.Received.IsZero() || r.Name == "" || len(r.Name) > 4096 || len(r.Sender) > 256 || len(r.Kind) > 64 {
		return false
	}
	for _, s := range []string{r.Name, r.Sender, r.Kind} {
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return false
		}
	}
	return true
}
func (r desktopArchivedReceipt) view() DesktopArchivedReceiptView {
	return DesktopArchivedReceiptView{Key: r.Key, Digest: r.Digest, Name: strconv.QuoteToASCII(r.Name), Kind: strconv.QuoteToASCII(r.Kind), Sender: strconv.QuoteToASCII(r.Sender), Size: strconv.FormatInt(r.Size, 10), Received: r.Received.UTC().Format(time.RFC3339Nano)}
}
func (r desktopArchivedReceipt) confirmation() string {
	v := r.view()
	return fmt.Sprintf("Restore the visibility of this exact receipt?\n\nName: %s\nSender: %s\nKind: %s\nSize: %s bytes\nReceived: %s\nTransfer key: %s\nContent SHA-256: %s\n\nThis restores only the inbox record. It does not move, delete, read, verify, recreate or overwrite a file. The saved bytes may have been moved or changed outside the app.", v.Name, v.Sender, v.Kind, v.Size, v.Received, v.Key, v.Digest)
}

func (a *App) listDesktopArchived(ctx context.Context) ([]desktopArchivedReceipt, error) {
	fail := errors.New("archived inbox unavailable; use a matching daemon and reload")
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodGet, "inbox/archived", nil, &raw, requestOptions{replyLimit: 2 << 20, expectStatus: http.StatusOK}); err != nil || !utf8.Valid(raw) {
		return nil, fail
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 10000 {
		return nil, fail
	}
	seen := map[string]bool{}
	items := make([]desktopArchivedReceipt, 0, len(rows))
	for _, row := range rows {
		fields, err := decodeObjectValue(row)
		if err != nil {
			return nil, fail
		}
		for _, key := range []string{"transfer_key", "digest", "name", "kind", "sender", "size", "received"} {
			val, ok := fields[key]
			if !ok || string(val) == "null" {
				return nil, fail
			}
		}
		// Refuse path/payload exposure or an unexpected response version.
		if len(fields) != 7 {
			return nil, fail
		}
		var item desktopArchivedReceipt
		if json.Unmarshal(row, &item) != nil || !item.valid() || seen[item.Key] {
			return nil, fail
		}
		seen[item.Key] = true
		items = append(items, item)
	}
	return items, nil
}
func (a *App) ArchivedInboxReceipts() ([]DesktopArchivedReceiptView, error) {
	items, err := a.listDesktopArchived(context.Background())
	if err != nil {
		return nil, err
	}
	out := make([]DesktopArchivedReceiptView, 0, len(items))
	for _, item := range items {
		out = append(out, item.view())
	}
	return out, nil
}
func (a *App) restoreDesktopArchived(ctx context.Context, key, digest string, confirm func(desktopArchivedReceipt) (bool, error)) (bool, error) {
	if !desktopDismissKey.MatchString(key) || !desktopDismissDigest.MatchString(digest) {
		return false, errors.New("select an exact archived receipt")
	}
	if !a.approvalMu.TryLock() {
		return false, errors.New("another item is being reviewed")
	}
	defer a.approvalMu.Unlock()
	find := func() (desktopArchivedReceipt, error) {
		items, err := a.listDesktopArchived(ctx)
		if err != nil {
			return desktopArchivedReceipt{}, err
		}
		for _, item := range items {
			if item.Key == key && item.Digest == digest {
				return item, nil
			}
		}
		return desktopArchivedReceipt{}, errors.New("archived receipt changed or is no longer archived; reload")
	}
	old, err := find()
	if err != nil {
		return false, err
	}
	yes, err := confirm(old)
	if err != nil {
		return false, errors.New("could not confirm archived receipt restoration")
	}
	if !yes {
		return false, nil
	}
	current, err := find()
	if err != nil || current.view() != old.view() || ctx.Err() != nil {
		return false, errors.New("archived receipt changed; reload")
	}
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodPost, "inbox/restore", map[string]string{"transfer_key": key, "expected_digest": digest}, &raw, requestOptions{replyLimit: 1024, expectStatus: http.StatusOK}); err != nil {
		return false, errors.New("restoration unconfirmed; reload before retrying")
	}
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil || compact.String() != `{"restored":true}` {
		return false, errors.New("restoration unconfirmed; reload before retrying")
	}
	return true, nil
}

// ForgetHiddenReceipts drops the records of all hidden items. Saved files stay.
func (a *App) ForgetHiddenReceipts() error {
	return a.request(context.Background(), http.MethodPost, "inbox/forget", map[string]any{}, nil)
}
