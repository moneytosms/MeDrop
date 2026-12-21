package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSyncGrantExpectedSenderFingerprint(t *testing.T) {
	a, b := startDaemonPair(t)
	const path = "/v1/sync/grants"
	root := canonicalTempDir(t)
	request := func(name, pin string, code int) []byte {
		t.Helper()
		return post(t, b, path, map[string]any{
			"name": name, "peer": "A", "root": root, "require_new": true,
			"expected_peer_fingerprint": pin,
		}, code)
	}
	request("malformed", "short-pin", http.StatusBadRequest)
	request("wrong-peer", strings.Repeat("0", 64), http.StatusConflict)
	if got := readSyncGrantsForCreateTest(t, b); len(got) != 0 {
		t.Fatal("creation with wrong pin saved a grant")
	}
	var grant SyncGrant
	if err := json.Unmarshal(request("matching", a.status.Fingerprint, http.StatusOK), &grant); err != nil {
		t.Fatal(err)
	}
	if grant.Fingerprint != a.status.Fingerprint || grant.Revision == "" || grant.AllowDelete || grant.AllowMetadata {
		t.Fatal("unexpected grant identity or policy")
	}
	post(t, b, "/v1/revoke", map[string]string{"name": "A"}, http.StatusOK)
	request("revoked", a.status.Fingerprint, http.StatusConflict)
	if got := readSyncGrantsForCreateTest(t, b); len(got) != 0 {
		t.Fatal("revoked selected sender retained or gained a grant")
	}
}
