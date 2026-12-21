package core

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestMetadataStoreFileURI(t *testing.T) {
	// The Windows CI runner exercises a real drive-letter database, not a
	// simulated URI. Delimiters must remain part of the file path everywhere.
	dir := filepath.Join(t.TempDir(), "state # % with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, metadataDBName)
	uri, err := url.Parse(metadataDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(path)
	if len(filepath.VolumeName(path)) == 2 {
		want = "/" + want
	}
	if uri.Scheme != "file" || uri.Host != "" || uri.Path != want || uri.Fragment != "" {
		t.Fatalf("incorrect database URI: %v", uri)
	}
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var mode string
	if err := st.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("expected WAL journaling, got %q: %v", mode, err)
	}
	var seq int
	var schema, filename string
	if err := st.db.QueryRow("PRAGMA database_list").Scan(&seq, &schema, &filename); err != nil {
		t.Fatal(err)
	}
	wantFile, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	actualFile, err := os.Stat(filename)
	if err != nil || !os.SameFile(wantFile, actualFile) {
		t.Fatalf("SQLite did not open the intended file: %v", err)
	}
}

// Inline daemon fixtures do not call Run, which normally closes the store.
// Release any lazily opened SQLite handle before testing removes the directory.
func cleanupFixtureStore(t *testing.T, d *daemon) {
	t.Helper()
	t.Cleanup(func() {
		if d.store != nil {
			if err := d.store.Close(); err != nil {
				t.Errorf("close fixture metadata store: %v", err)
			}
		}
	})
}
