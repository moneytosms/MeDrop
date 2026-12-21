package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type createSyncGrantRequest struct {
	SyncGrant
	RequireNew bool `json:"require_new"`
}

func TestSyncGrantRequireNewPreservesExisting(t *testing.T) {
	a, b := startDaemonPair(t)
	src, dst := canonicalTempDir(t), canonicalTempDir(t)
	grant := addGrant(t, b, SyncGrant{
		Name: "docs", Peer: "A", Root: dst, AllowDelete: true, AllowMetadata: true,
	})
	mustWriteFile(t, filepath.Join(src, "notes.txt"), "original")
	if code, _, response := runSyncAPI(a, SyncRequest{
		Peer: "B", Grant: grant.Name, Source: src, Delete: true,
	}); code != http.StatusOK {
		t.Fatalf("set baseline: %d %s", code, response)
	}
	baselinePath := syncManifestPath(b.dir, grant.Name)
	baseline, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	replacement := SyncGrant{Name: grant.Name, Peer: "A", Root: canonicalTempDir(t)}
	post(t, b, "/v1/sync/grants", createSyncGrantRequest{replacement, true}, http.StatusConflict)
	got := readSyncGrantsForCreateTest(t, b)
	if len(got) != 1 || got[0] != grant {
		t.Fatal("rejected create changed the existing grant")
	}
	after, err := os.ReadFile(baselinePath)
	if err != nil || !bytes.Equal(after, baseline) {
		t.Fatalf("rejected create changed the existing baseline: %v", err)
	}
	updated := addGrant(t, b, replacement)
	if updated.Root != replacement.Root || updated.Revision == grant.Revision ||
		updated.AllowDelete || updated.AllowMetadata || updated.Fingerprint != grant.Fingerprint {
		t.Fatal("existing clients can no longer replace their own grants")
	}
	mustNotExist(t, baselinePath)
}

func TestSyncGrantRequireNewConcurrent(t *testing.T) {
	a, b := startDaemonPair(t)
	const path = "/v1/sync/grants"
	post(t, b, path, createSyncGrantRequest{
		SyncGrant:  SyncGrant{Name: "unpaired", Peer: "unknown", Root: canonicalTempDir(t)},
		RequireNew: true,
	}, http.StatusBadRequest)
	type result struct {
		status int
		root   string
	}
	start, results := make(chan struct{}), make(chan result, 2)
	for i := 0; i < 2; i++ {
		root := canonicalTempDir(t)
		payload, err := json.Marshal(createSyncGrantRequest{
			SyncGrant:  SyncGrant{Name: "docs", Peer: "A", Root: root},
			RequireNew: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			<-start
			code, _ := callControl(b, "POST", path, payload)
			results <- result{code, root}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.status == http.StatusConflict {
		first, second = second, first
	}
	if first.status != http.StatusOK || second.status != http.StatusConflict {
		t.Fatalf("expected one successful create and one conflict; got %d, %d", first.status, second.status)
	}
	grants := readSyncGrantsForCreateTest(t, b)
	if len(grants) != 1 || grants[0].Root != first.root || grants[0].Revision == "" ||
		grants[0].Fingerprint != a.status.Fingerprint {
		t.Fatal("saved grant did not match the only successful create")
	}
}

func readSyncGrantsForCreateTest(t *testing.T, receiver *testDaemon) []SyncGrant {
	t.Helper()
	code, body := callControl(receiver, "GET", "/v1/sync/grants", nil)
	var grants []SyncGrant
	if code != http.StatusOK {
		t.Fatalf("read grants: status %d", code)
	}
	if err := json.Unmarshal(body, &grants); err != nil {
		t.Fatal(err)
	}
	return grants
}
