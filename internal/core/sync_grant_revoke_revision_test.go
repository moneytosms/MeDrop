package core

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestRevisionCheckedRevokeDoesNotRemoveReplacementGrant(t *testing.T) {
	a, b := startDaemonPair(t)
	// Two explicit local selections in turn use the same grant name.
	oldRoot, newRoot := canonicalTempDir(t), canonicalTempDir(t)
	marker := filepath.Join(newRoot, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep this local file"), 0600); err != nil {
		t.Fatal(err)
	}
	save := func(root string) SyncGrant {
		var out SyncGrant
		b := post(t, b, "/v1/sync/grants", map[string]any{"name": "docs", "peer": "A", "root": root}, http.StatusOK)
		if err := json.Unmarshal(b, &out); err != nil || out.Revision == "" || out.Fingerprint != a.status.Fingerprint {
			t.Fatal("invalid grant receipt")
		}
		return out
	}
	old := save(oldRoot)
	current := save(newRoot)
	if old.Revision == current.Revision {
		t.Fatal("replacement did not receive a fresh revision")
	}
	const path = "/v1/sync/grants/docs"
	try := func(query string, want int) {
		t.Helper()
		got, _ := callControl(b, http.MethodDelete, path+query, nil)
		if got != want {
			t.Fatalf("revoke got %d, want %d", got, want)
		}
	}
	query := func(s string) string { return "?" + url.Values{"expected_revision": {s}}.Encode() }
	try(query(""), http.StatusBadRequest)
	try(query(old.Revision)+"&expected_revision="+current.Revision, http.StatusBadRequest)
	try(query(old.Revision), http.StatusConflict)
	_, list := callControl(b, http.MethodGet, "/v1/sync/grants", nil)
	var out []SyncGrant
	if err := json.Unmarshal(list, &out); err != nil || len(out) != 1 || out[0].Revision != current.Revision || out[0].Root != newRoot {
		t.Fatal("stale confirmation changed the current receiving grant")
	}
	try(query(current.Revision), http.StatusOK)
	try(query(current.Revision), http.StatusConflict)
	read, err := os.ReadFile(marker)
	if err != nil || string(read) != "keep this local file" {
		t.Fatal("revocation modified the local destination")
	}
	_ = save(oldRoot)
	try("", http.StatusOK)
	try("", http.StatusNotFound)
}
