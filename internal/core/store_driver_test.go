package core

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMetadataDriverRetainsConnectionSafety(t *testing.T) {
	dir := t.TempDir()
	s, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		pragma string
		want   int
	}{
		{"busy_timeout", 5000},
		{"synchronous", 2},
		{"foreign_keys", 1},
	} {
		var value int
		if err := s.db.QueryRow("PRAGMA " + tc.pragma).Scan(&value); err != nil || value != tc.want {
			t.Fatalf("PRAGMA %s = %d, want %d: %v", tc.pragma, value, tc.want, err)
		}
	}
	var mode string
	if err := s.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode = %q: %v", mode, err)
	}

	// Both drivers must begin immediate transactions: even without a write
	// in the first transaction a second connection cannot acquire the
	// writer lock. Use a zero-duration timeout for this test connection only.
	other, err := sql.Open(metadataDriver, metadataDSN(filepath.Join(dir, metadataDBName)))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetMaxOpenConns(1)
	other.SetMaxIdleConns(1)
	if _, err := other.Exec("PRAGMA busy_timeout = 0"); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := other.Exec("INSERT INTO meta (key,value) VALUES ('lock-test','second')"); err == nil {
		t.Fatal("second writer acquired an immediate transaction's lock")
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec("INSERT INTO meta (key,value) VALUES ('lock-test','second')"); err != nil {
		t.Fatalf("writer lock not released after rollback: %v", err)
	}
}
