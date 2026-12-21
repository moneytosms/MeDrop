package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var revokeGrantName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$`)

// RevokeReviewedSyncGrant never falls back to the legacy revoke route: an old
// daemon can accept that route while ignoring review preconditions.
func RevokeReviewedSyncGrant(ctx context.Context, state, name, revision string) error {
	if !revokeGrantName.MatchString(name) {
		return errors.New("invalid grant name")
	}
	if _, err := hex.DecodeString(revision); len(revision) != 64 || err != nil {
		return errors.New("expected a full 64-digit grant revision")
	}
	body := struct {
		Name             string `json:"name"`
		ExpectedRevision string `json:"expected_revision"`
	}{Name: name, ExpectedRevision: strings.ToLower(revision)}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "sync/revoke-grant", body, 1024)
	var receipt struct {
		OK bool `json:"ok"`
	}
	if err != nil || json.Unmarshal(raw, &receipt) != nil || !receipt.OK {
		return errors.New("could not confirm removal; refresh receiving grants and ensure the daemon is current")
	}
	return nil
}
