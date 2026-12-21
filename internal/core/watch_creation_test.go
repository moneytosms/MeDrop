package core

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestWatchCanBeCreatedPausedOnlyForSelectedPeer(t *testing.T) {
	a, b := startDaemonPair(t)
	path := "/v1/sync/watches"
	src := canonicalTempDir(t)
	request := func(pin string, paused bool, expectedCode int) []byte {
		t.Helper()
		return post(t, a, path, map[string]any{
			"action": "add", "peer": "B", "grant": "docs", "source": src,
			"interval_seconds": 3600, "start_paused": paused, "expected_peer_fingerprint": pin,
		}, expectedCode)
	}
	read := func() []SyncWatch {
		t.Helper()
		code, raw := callControl(a, http.MethodGet, path, nil)
		var watches []SyncWatch
		if err := json.Unmarshal(raw, &watches); code != http.StatusOK || err != nil {
			t.Fatalf("watch list unavailable: %d %v", code, err)
		}
		return watches
	}

	request("", true, http.StatusBadRequest)
	request("not-a-pin", true, http.StatusBadRequest)
	request(strings.Repeat("0", 64), true, http.StatusConflict)
	if len(read()) != 0 {
		t.Fatal("invalid pins created a schedule")
	}
	var paused SyncWatch
	if err := json.Unmarshal(request(b.status.Fingerprint, true, http.StatusOK), &paused); err != nil {
		t.Fatal(err)
	}
	if paused.ID == "" || !paused.Paused || paused.Fingerprint != b.status.Fingerprint ||
		paused.Delete || paused.PreserveTimes || paused.PreserveMode || !paused.LastOK.IsZero() {
		t.Fatal("unsafe newly saved watch or unexpected identity")
	}
	var original SyncWatch
	if err := json.Unmarshal(request("", false, http.StatusOK), &original); err != nil ||
		original.ID == "" || original.Paused {
		t.Fatal("legacy creation changed")
	}
	got := read()
	if len(got) != 2 {
		t.Fatalf("expected exactly two entries, got %d", len(got))
	}
	for _, entry := range got {
		if entry.ID == paused.ID && entry != paused {
			t.Fatal("paused watch did not persist")
		}
	}
	post(t, a, "/v1/revoke", map[string]string{"name": "B"}, http.StatusOK)
	request(b.status.Fingerprint, true, http.StatusConflict)
	post(t, a, path, map[string]any{
		"action": "resume", "id": paused.ID, "start_paused": true,
	}, http.StatusBadRequest)
}
