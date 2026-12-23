//go:build !android && metadata_native_sqlite && cgo

package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestMetadataDriverInteroperability(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state # % with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, metadataDBName)
	// Construct a real pre-upgrade database with the old driver and exact
	// portable connection options, using the existing schema/save routines.
	openOld := func() *sqliteStore {
		raw, err := sql.Open("sqlite", portableMetadataDSN(path))
		if err != nil {
			t.Fatal(err)
		}
		raw.SetMaxOpenConns(1)
		raw.SetMaxIdleConns(1)
		s := &sqliteStore{db: raw, path: path, cache: newStoreCache()}
		t.Cleanup(func() { _ = s.Close() })
		if err := s.ensureSchema(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	old := openOld()
	data, err := old.load()
	if err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("a", 64)
	data.Peers["desk"] = Peer{Name: "desk", Fingerprint: pin, Address: "127.0.0.1:8123"}
	data.Queue = []Job{{ID: "queued", Peer: "desk", TargetFingerprint: pin, Kind: "text", Status: "queued", Text: "pending content"}}
	data.Inbox = []Item{{TransferKey: "receipt", Path: "inbox/x", Name: "x.txt", Digest: "digest", Size: 5, Kind: "file", Sender: "desk"}}
	data.Grants["docs"] = SyncGrant{Name: "docs", Peer: "desk", Root: filepath.Join(dir, "allowed"), Revision: "r1"}
	data.Watches["watch"] = SyncWatch{ID: "watch", Peer: "desk", Grant: "docs"}
	data.PeerBook.Favorites["desk"] = "favorite"
	data.Config = DaemonConfig{
		Receiving: ReceivingSettings{ConflictPolicy: "rename", PreserveTimes: true},
		PerPeer:   map[string]PeerReceiving{"desk": {ReceivingDir: filepath.Join(dir, "receive")}},
	}
	if err := old.save(data); err != nil {
		t.Fatal(err)
	}
	want, err := old.load()
	if err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	native, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer native.Close()
	got, err := native.load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatal("native driver changed existing metadata on first open")
	}
	got.Queue[0].Status = "paused"
	if err := native.save(got); err != nil {
		t.Fatal(err)
	}
	if err := native.Close(); err != nil {
		t.Fatal(err)
	}
	old = openOld()
	reopened, err := old.load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, reopened) {
		t.Fatal("portable driver could not read metadata written by native driver")
	}

	// Schema version guards must survive driver changes, not silently reset
	// or downgrade an unsupported newer database.
	if _, err := old.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", storeSchemaVersion+1)); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := openStore(dir); err == nil {
		s.Close()
		t.Fatal("native driver reopened an unsupported newer schema")
	}
}
