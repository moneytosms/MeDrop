package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
	"unicode"
	"unicode/utf8"
)

// ForwardInbox asks the daemon to freeze exactly the verified managed receipt,
// never supplies an arbitrary path, and returns only the durable new job ID.
func ForwardInbox(ctx context.Context, state, key, digest, peer, pin string) (string, error) {
	if !inboxDismissKey.MatchString(key) || !inboxDismissDigest.MatchString(digest) || !inboxDismissDigest.MatchString(pin) || peer == "" || len(peer) > 100 || !utf8.ValidString(peer) {
		return "", errors.New("use exact inbox key, digest, paired peer and full lowercase fingerprint")
	}
	for _, r := range peer {
		if unicode.IsControl(r) {
			return "", errors.New("invalid paired peer")
		}
	}
	body := map[string]string{"transfer_key": key, "expected_digest": digest, "peer": peer, "target_fingerprint": pin}
	raw, _, status, err := callWithReplyHeadersTimeout(ctx, state, http.MethodPost, "inbox/forward", body, 1024, nil, 2*time.Minute)
	var receipt struct {
		TransferID string `json:"transfer_id"`
	}
	var compact bytes.Buffer
	if err != nil || status != http.StatusAccepted || json.Unmarshal(raw, &receipt) != nil || !inboxDismissDigest.MatchString(receipt.TransferID) || json.Compact(&compact, raw) != nil {
		return "", errors.New("forward queue not confirmed; inspect transfers before retrying")
	}
	expected, _ := json.Marshal(receipt)
	if compact.String() != string(expected) {
		return "", errors.New("forward queue not confirmed; inspect transfers before retrying")
	}
	return receipt.TransferID, nil
}
