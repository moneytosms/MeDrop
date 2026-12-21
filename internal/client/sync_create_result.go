package client

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type SyncCreateResultState string

const (
	SyncCreateConfirmedCreated SyncCreateResultState = "confirmed_created"
	SyncCreateUnknown          SyncCreateResultState = "unknown"
)

func validSyncCreateResultID(s string) bool {
	if len(s) != 32 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// LookupSyncCreateResult checks for a historical receipt only. It never sends
// bytes, submits a write token, or retries an uncertain create.
func LookupSyncCreateResult(ctx context.Context, state, peer, pin, id string) (SyncCreateResultState, error) {
	const failure = "could not check the create result; outcome is unknown"
	if peer == "" || len(peer) > 100 || !utf8.ValidString(peer) || strings.ContainsFunc(peer, unicode.IsControl) ||
		!validSyncCreatePin(pin) || !validSyncCreateResultID(id) {
		return SyncCreateUnknown, errors.New("choose a paired recipient, full fingerprint, and 32-digit lowercase result ID")
	}
	q := struct {
		Peer string `json:"peer"`
		Pin  string `json:"target_fingerprint"`
		ID   string `json:"result_id"`
	}{peer, pin, id}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, _, status, err := callWithReplyHeaders(ctx, state, http.MethodPost, "sync/create-result", q, 1024, nil)
	if err != nil || status != http.StatusOK {
		return SyncCreateUnknown, errors.New(failure)
	}

	// Read the single literal member, rather than accepting duplicate keys
	// that could turn a malformed response into false confirmation.
	d := json.NewDecoder(bytes.NewReader(raw))
	open, openErr := d.Token()
	key, keyErr := d.Token()
	var result SyncCreateResultState
	readErr := d.Decode(&result)
	closeToken, closeErr := d.Token()
	if openErr != nil || open != json.Delim('{') || keyErr != nil || key != "state" || readErr != nil ||
		closeErr != nil || closeToken != json.Delim('}') || d.Decode(new(any)) != io.EOF ||
		(result != SyncCreateConfirmedCreated && result != SyncCreateUnknown) {
		return SyncCreateUnknown, errors.New(failure)
	}
	return result, nil
}
