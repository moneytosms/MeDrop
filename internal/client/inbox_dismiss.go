package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
)

var inboxDismissKey = regexp.MustCompile(`^[a-f0-9]{64}-[a-f0-9]{64}-(0|[1-9][0-9]{0,3})$`)
var inboxDismissDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// DismissInbox hides the exact reviewed receipt, never touching the saved file.
// A malformed or unconfirmed response is not success; there is no fallback.
func DismissInbox(ctx context.Context, state, key, digest string) error {
	if !inboxDismissKey.MatchString(key) || !inboxDismissDigest.MatchString(digest) {
		return errors.New("use the exact transfer key and full lowercase digest from the inbox")
	}
	body := struct {
		Key    string `json:"transfer_key"`
		Digest string `json:"expected_digest"`
	}{key, digest}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "inbox/dismiss", body, 1024)
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, raw) != nil || compact.String() != `{"dismissed":true}` {
		return errors.New("could not confirm inbox dismissal; refresh the inbox")
	}
	return nil
}
