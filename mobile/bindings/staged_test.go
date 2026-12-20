package bindings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type cleanupReply struct {
	RemovedEntries int      `json:"removed_entries"`
	RemovedBytes   int64    `json:"removed_bytes"`
	KeptEntries    int      `json:"kept_entries"`
	KeptBytes      int64    `json:"kept_bytes"`
	Skipped        []string `json:"skipped"`
}

func stageEntry(t *testing.T, root, name, content string, modified time.Time) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "document.bin")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, modified, modified); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(dir, modified, modified); err != nil {
		t.Fatal(err)
	}
	return file
}

func runCleanup(t *testing.T, root string, keep []string, options string) cleanupReply {
	t.Helper()
	encoded, err := json.Marshal(keep)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := CleanupStagedFiles(root, string(encoded), options)
	if err != nil {
		t.Fatal(err)
	}
	var reply cleanupReply
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatalf("cleanup reply %q: %v", raw, err)
	}
	return reply
}

func TestCleanupStagedFilesKeepsReferencedJobs(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	old := stageEntry(t, root, "old-complete", "old", now.Add(-72*time.Hour))
	recent := stageEntry(t, root, "recent-complete", "recent", now)
	referenced := stageEntry(t, root, "queued", "queued bytes", now.Add(-72*time.Hour))
	reply := runCleanup(t, root,
		[]string{referenced},
		`{"max_age_seconds":0,"max_bytes":0,"keep_latest":0,"min_age_seconds":0}`)
	if reply.RemovedEntries != 2 || reply.KeptEntries != 1 || reply.RemovedBytes == 0 {
		t.Fatalf("unexpected cleanup: %+v", reply)
	}
	for _, gone := range []string{old, recent} {
		if _, err := os.Lstat(filepath.Dir(gone)); !os.IsNotExist(err) {
			t.Fatalf("completed staged entry survived: %s (%v)", gone, err)
		}
	}
	if _, err := os.Stat(referenced); err != nil {
		t.Fatalf("referenced staged file was removed: %v", err)
	}
}

func TestCleanupStagedFilesAgeLatestAndBytes(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	var files []string
	for i, age := range []time.Duration{4 * time.Hour, 3 * time.Hour, 2 * time.Hour, time.Hour} {
		files = append(files, stageEntry(t, root, string(rune('a'+i)), strings.Repeat("x", 100), now.Add(-age)))
	}
	reply := runCleanup(t, root, nil, `{"keep_latest":2,"min_age_seconds":0}`)
	if reply.RemovedEntries != 2 || reply.KeptEntries != 2 {
		t.Fatalf("keep_latest: %+v", reply)
	}
	if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
		t.Fatal("oldest entry survived keep_latest")
	}
	if _, err := os.Stat(files[3]); err != nil {
		t.Fatal("newest entry was removed by keep_latest")
	}
	expired := stageEntry(t, root, "expired", "expired", now.Add(-48*time.Hour))
	reply = runCleanup(t, root, nil, `{"max_age_seconds":86400,"keep_latest":100,"min_age_seconds":0}`)
	if reply.RemovedEntries != 1 {
		t.Fatalf("max age: %+v", reply)
	}
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatal("expired staged entry survived")
	}
	large := stageEntry(t, root, "large", strings.Repeat("y", 1000), now.Add(-3*time.Hour))
	reply = runCleanup(t, root, nil, `{"max_bytes":300,"keep_latest":100,"min_age_seconds":0}`)
	if reply.RemovedEntries == 0 || reply.KeptBytes > 300 {
		t.Fatalf("max bytes: %+v", reply)
	}
	if _, err := os.Stat(large); !os.IsNotExist(err) {
		t.Fatal("largest/oldest entry survived max_bytes")
	}
}

func TestCleanupStagedFilesRefusesSymlinksAndEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.bin")
	if err := os.WriteFile(victim, []byte("do not remove"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	stageEntry(t, root, "normal", "normal", time.Now().Add(-time.Hour))
	reply := runCleanup(t, root, nil, `{"keep_latest":0,"min_age_seconds":0}`)
	if reply.RemovedEntries != 1 {
		t.Fatalf("expected only the real entry removed: %+v", reply)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("cleanup removed the symlink entry instead of refusing it")
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "do not remove" {
		t.Fatalf("cleanup followed a symlink outside the staged folder: %q (%v)", got, err)
	}
	if len(reply.Skipped) == 0 {
		t.Fatal("symlink refusal was not reported")
	}

	linkedRoot := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(root, linkedRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanupStagedFiles(linkedRoot, "[]", `{"keep_latest":0}`); err == nil {
		t.Fatal("accepted a symlinked staged root")
	}
	fileRoot := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(fileRoot, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanupStagedFiles(fileRoot, "[]", `{"keep_latest":0}`); err == nil {
		t.Fatal("accepted a regular file as the staged root")
	}
}

func TestCleanupStagedFilesValidationAndMissingRoot(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.bin")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	stageEntry(t, root, "entry", "entry", time.Now().Add(-time.Hour))
	reply := runCleanup(t, root, []string{outside}, `{"keep_latest":0,"min_age_seconds":0}`)
	if reply.RemovedEntries != 1 {
		t.Fatalf("outside keep path changed cleanup: %+v", reply)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("cleanup removed a file outside its root")
	}
	for _, bad := range []string{
		`{"max_age_seconds":-1}`,
		`{"max_bytes":-1}`,
		`{"keep_latest":-1}`,
		`{"min_age_seconds":-1}`,
		`{"unknown":1}`,
	} {
		if _, err := CleanupStagedFiles(root, "[]", bad); err == nil {
			t.Fatalf("accepted invalid options %s", bad)
		}
	}
	if _, err := CleanupStagedFiles(root, "{", `{"keep_latest":0}`); err == nil {
		t.Fatal("accepted invalid keep list")
	}
	missing := filepath.Join(t.TempDir(), "not-created")
	reply = runCleanup(t, missing, nil, `{"keep_latest":0}`)
	if reply.RemovedEntries != 0 || reply.KeptEntries != 0 {
		t.Fatalf("missing root should be a no-op: %+v", reply)
	}
}

func TestCleanupStagedFilesDefaultKeepsLatest(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for i := 0; i < 30; i++ {
		stageEntry(t, root, "entry-"+string(rune('a'+i%26))+"-"+time.Duration(i).String(),
			"x", now.Add(-time.Duration(30-i)*time.Minute))
	}
	reply := runCleanup(t, root, nil, `{"min_age_seconds":0}`)
	if reply.RemovedEntries != 5 || reply.KeptEntries != 25 {
		t.Fatalf("default keep_latest: %+v", reply)
	}
}
