package bindings

import (
	"encoding/json"
	"errors"
	"net/http"
	"unicode/utf8"

	"deviceshare/internal/client"
)

var errArchivedInbox = errors.New("archived inbox action not confirmed; reload before retrying")

func (s *Session) archivedInbox() ([]client.ArchivedInboxReceipt, error) {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil {
		return nil, errArchivedInbox
	}
	rows, e := client.ArchivedInboxReceipts(s.ctx, s.state)
	if e != nil {
		return nil, errArchivedInbox
	}
	for _, r := range rows {
		if len(r.Name) > 4096 || len(r.Sender) > 100 || len(r.Kind) > 32 || !utf8.ValidString(r.Name) || !utf8.ValidString(r.Sender) || !utf8.ValidString(r.Kind) || r.Received.IsZero() {
			return nil, errArchivedInbox
		}
	}
	return rows, nil
}

// ArchivedInbox returns only archived receipt metadata. No paths or payloads
// are exposed, and no operating-system file is opened or changed.
func (s *Session) ArchivedInbox() (string, error) {
	rows, e := s.archivedInbox()
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(rows)
	return string(raw), e
}

// RestoreArchivedInbox requires an exact currently archived receipt and shared
// core key/digest confirmation. Only visibility changes, never file contents.
func (s *Session) RestoreArchivedInbox(key, digest string) (bool, error) {
	rows, e := s.archivedInbox()
	if e != nil {
		return false, e
	}
	for _, r := range rows {
		if r.Key == key && r.Digest == digest {
			if e = client.RestoreInbox(s.ctx, s.state, key, digest); e != nil {
				return false, errArchivedInbox
			}
			return true, nil
		}
	}
	return false, errArchivedInbox
}

// ForgetArchivedInbox drops the records of all hidden items. Saved files stay.
func (s *Session) ForgetArchivedInbox() error {
	_, err := s.callResponse(s.ctx, http.MethodPost, "inbox/forget", "{}", homeReplyLimit, profileTimeout)
	return err
}
