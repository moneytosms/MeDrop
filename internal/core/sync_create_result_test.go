package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSyncCreateResultStoreOwnerExpiryAndBound(t *testing.T) {
	ctx := context.Background()
	dir := canonicalTempDir(t)
	store, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	now := time.Now().Truncate(time.Millisecond)
	pin, other, revision := strings.Repeat("a", 64), strings.Repeat("f", 64), strings.Repeat("b", 64)
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	if err := store.insertSyncCreateResult(ctx, id(1), pin, revision, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.lookupSyncCreateResult(ctx, id(1), other, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong peer should have no row: %v", err)
	}
	if got, err := store.lookupSyncCreateResult(ctx, id(1), pin, now); err != nil || got != revision {
		t.Fatalf("confirmed success missing: %v", err)
	}
	if _, err := store.lookupSyncCreateResult(ctx, id(1), pin, now.Add(syncCreateResultTTL)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expired row should be unknown: %v", err)
	}
	for i := 2; i <= syncCreateResultPinLimit+1; i++ {
		if err := store.insertSyncCreateResult(ctx, id(i), pin, revision, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.lookupSyncCreateResult(ctx, id(1), pin, now.Add(time.Minute)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("oldest per-peer row was not evicted: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	finalID := id(syncCreateResultPinLimit + 1)
	if got, err := store.lookupSyncCreateResult(ctx, finalID, pin, now.Add(2*time.Minute)); err != nil || got != revision {
		t.Fatalf("result not durable across reopen: %v", err)
	}
	if err := pruneSyncCreateResults(ctx, store.db, now.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.lookupSyncCreateResult(ctx, finalID, pin, now.Add(2*time.Minute)); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("pruned record still exists: %v", err)
	}
}

func TestSyncCreateResultStrictLookupBody(t *testing.T) {
	id := strings.Repeat("c", 32)
	one := fmt.Sprintf(`{"result_id":%q}`, id)
	for _, body := range []string{`{}`, `{"result_id":null}`, one + `{}`, fmt.Sprintf(`{"result_id":%q,"result_id":%q}`, id, id), strings.ToUpper(one)} {
		if _, ok := decodeSyncCreateResultID(strings.NewReader(body)); ok {
			t.Fatal("accepted malformed result lookup")
		}
	}
	if got, ok := decodeSyncCreateResultID(strings.NewReader(one)); !ok || got != id {
		t.Fatal("refused well-formed result lookup")
	}
}

func TestSyncCreateResultRecordingIgnoresDisconnectedRequest(t *testing.T) {
	pin, revision, id := strings.Repeat("b", 64), strings.Repeat("d", 64), strings.Repeat("e", 32)
	dir := canonicalTempDir(t)
	store, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	grant := SyncGrant{Name: "docs", Peer: "sender", Fingerprint: pin, Revision: revision}
	d := daemon{store: store, data: db{Grants: map[string]SyncGrant{"docs": grant}, Peers: map[string]Peer{"sender": {Fingerprint: pin}}}}
	req, cancel := context.WithCancel(context.Background())
	cancel()
	// Exercise post-fsync bookkeeping only. The paired test verifies the
	// handler never reaches this helper before successful filesystem publish.
	d.recordSyncCreateResult(req, &syncCreateRecord{
		syncCreateSelection: syncCreateSelection{Grant: grant.Name, Revision: revision},
		pin:                 pin, resultID: id, grant: grant,
	})
	if !d.syncCreateResultConfirmed(context.Background(), id, pin) {
		t.Fatal("disconnected request prevented recording an already committed publication")
	}
	delete(d.data.Peers, "sender")
	if d.syncCreateResultConfirmed(context.Background(), id, pin) {
		t.Fatal("lookup returned confirmation after the owner peer was revoked")
	}
}
