package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExplicitSyncGrantRevokeRequiresExactCurrentRevision(t *testing.T) {
	_, receiver := startDaemonPair(t)
	old := addGrant(t, receiver, SyncGrant{Name: "docs", Peer: "A", Root: canonicalTempDir(t)})
	current := addGrant(t, receiver, SyncGrant{Name: "docs", Peer: "A", Root: canonicalTempDir(t)})
	if old.Revision == current.Revision {
		t.Fatal("replacement grant did not receive a new revision")
	}
	marker := filepath.Join(current.Root, "existing.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	validBody := fmt.Sprintf(`{"name":"docs","expected_revision":%q}`, current.Revision)
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		code, got := callControl(receiver, method, path, []byte(body))
		if code != want {
			t.Fatalf("unexpected status: got %d (%s), want %d", code, got, want)
		}
		return got
	}
	call(http.MethodDelete, syncGrantRevokePath, validBody, http.StatusMethodNotAllowed)
	call(http.MethodPost, syncGrantRevokePath+"?legacy=true", validBody, http.StatusBadRequest)
	for _, body := range []string{
		`{"name":"docs"}`, `{"name":null,"expected_revision":"x"}`,
		`{"name":"docs","expected_revision":null}`, validBody + `{}`, validBody + strings.Repeat(" ", 1024),
		`{"name":"docs","name":"docs","expected_revision":"` + current.Revision + `"}`,
		`{"name":"docs","expected_revision":"` + old.Revision + `","expected_revision":"` + current.Revision + `"}`,
		strings.Replace(validBody, "\"name\"", "\"Name\"", 1),
		strings.Replace(validBody, "\"name\"", "\"unrecognized\"", 1),
	} {
		call(http.MethodPost, syncGrantRevokePath, body, http.StatusBadRequest)
	}
	call(http.MethodPost, syncGrantRevokePath, fmt.Sprintf(`{"name":"docs","expected_revision":%q}`, old.Revision), http.StatusConflict)
	var grants []SyncGrant
	b := call(http.MethodGet, "/v1/sync/grants", "", http.StatusOK)
	if err := json.Unmarshal(b, &grants); err != nil || len(grants) != 1 || grants[0] != current {
		t.Fatalf("replacement grant changed: %v (%s)", err, b)
	}
	b = call(http.MethodPost, syncGrantRevokePath, validBody, http.StatusOK)
	if strings.TrimSpace(string(b)) != `{"ok":true}` {
		t.Fatalf("unexpected revoke receipt: %s", b)
	}
	call(http.MethodPost, syncGrantRevokePath, validBody, http.StatusConflict)
	got, err := os.ReadFile(marker)
	if err != nil || string(got) != "keep" {
		t.Fatalf("revocation modified a destination file: %v", err)
	}
}
