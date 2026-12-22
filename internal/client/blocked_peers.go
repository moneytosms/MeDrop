package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

type BlockedPeer struct {
	Name        string    `json:"name"`
	Fingerprint string    `json:"fingerprint"`
	Revision    string    `json:"revision"`
	BlockedAt   time.Time `json:"blocked_at"`
}

func (b BlockedPeer) valid() bool {
	return b.Name != "" && len(b.Name) <= 100 && validSyncCreatePin(b.Fingerprint) && validSyncCreatePin(b.Revision) && !b.BlockedAt.IsZero()
}

// LookupBlockTarget confirms the reviewed alias and exact pin remain present.
// BlockPeer atomically rechecks both; no name-only or revoke fallback.
func LookupBlockTarget(ctx context.Context, state, name, pin string) error {
	if name == "" || len(name) > 100 || !validSyncCreatePin(pin) {
		return errors.New("use an exact paired name and lowercase full fingerprint")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "peers", nil, 2<<20)
	var rows []struct {
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	if err != nil || json.Unmarshal(raw, &rows) != nil {
		return errors.New("could not review paired devices")
	}
	for _, p := range rows {
		if p.Name == name && p.Fingerprint == pin {
			return nil
		}
	}
	return errors.New("paired identity changed; review devices again")
}

func BlockPeer(ctx context.Context, state, name, pin string) (BlockedPeer, error) {
	if name == "" || len(name) > 100 || !validSyncCreatePin(pin) {
		return BlockedPeer{}, errors.New("use an exact paired name and lowercase full fingerprint")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "peers/block", map[string]string{"name": name, "fingerprint": pin}, 2048)
	var b BlockedPeer
	if err != nil || json.Unmarshal(raw, &b) != nil || !b.valid() || b.Name != name || b.Fingerprint != pin {
		return BlockedPeer{}, errors.New("could not confirm block; refresh blocked identities")
	}
	return b, nil
}

func ListBlockedPeers(ctx context.Context, state string) ([]BlockedPeer, error) {
	raw, err := callWithReplyLimit(ctx, state, http.MethodGet, "peers/blocked", nil, 1<<20)
	var rows []BlockedPeer
	if err != nil || json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 1024 {
		return nil, errors.New("could not list blocked identities")
	}
	seen := map[string]bool{}
	for _, b := range rows {
		if !b.valid() || seen[b.Fingerprint] {
			return nil, errors.New("invalid blocked identities reply")
		}
		seen[b.Fingerprint] = true
	}
	return rows, nil
}

// UnblockPeer never pairs or resumes work. Only the exact reviewed record
// revision can be removed; a stale confirmation cannot unblock a new block.
func UnblockPeer(ctx context.Context, state, pin, revision string) error {
	if !validSyncCreatePin(pin) || !validSyncCreatePin(revision) {
		return errors.New("use exact lowercase fingerprint and revision")
	}
	raw, err := callWithReplyLimit(ctx, state, http.MethodPost, "peers/unblock", map[string]string{"fingerprint": pin, "revision": revision}, 1024)
	var reply struct {
		Fingerprint string `json:"fingerprint"`
		Revision    string `json:"revision"`
		Unblocked   bool   `json:"unblocked"`
	}
	if err != nil || json.Unmarshal(raw, &reply) != nil || !reply.Unblocked || reply.Fingerprint != pin || reply.Revision != revision {
		return errors.New("could not confirm unblock; refresh blocked identities")
	}
	return nil
}
