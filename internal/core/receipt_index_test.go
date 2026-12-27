package core

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestReceiptIndexPreservesOrderedLegacyConflicts(t *testing.T) {
	ledger := []Item{
		{TransferKey: "first", Path: "shared", Dismissed: true},
		{TransferKey: "second", Path: "other"},
		{TransferKey: "second", Path: "shared"},
		{TransferKey: "", Path: "legacy"},
	}
	var index receiptIndex
	verify := func() {
		t.Helper()
		for _, key := range []string{"first", "second", "third", "", "missing"} {
			for _, path := range []string{"shared", "other", "legacy", "new", "missing"} {
				for _, checkPath := range []bool{false, true} {
					var want Item
					var keyMatch, conflict bool
					for _, item := range ledger {
						if item.TransferKey == key || checkPath && item.Path == path {
							want, keyMatch, conflict = item, item.TransferKey == key, true
							break
						}
					}
					got, gotKey, gotConflict := index.firstConflict(ledger, key, path, checkPath)
					if got != want || gotKey != keyMatch || gotConflict != conflict {
						t.Fatalf("index differs from ordered ledger lookup for %q %q %v: %+v %v %v; want %+v %v %v", key, path, checkPath, got, gotKey, gotConflict, want, keyMatch, conflict)
					}
				}
			}
		}
	}
	verify()
	ledger[1].Dismissed = true
	ledger = append(ledger, Item{TransferKey: "third", Path: "new"})
	verify()
	// A shortened ledger defensively invalidates the index.
	ledger = ledger[:2]
	verify()
}

func TestReceiptAppendPersistsAndMaintainsSnapshotCache(t *testing.T) {
	dir := t.TempDir()
	d := &daemon{dir: dir, data: db{Queue: []Job{{ID: "job", Status: "queued"}}}}
	cleanupFixtureStore(t, d)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	// Force any attempt to take the full snapshot path to fail. The direct
	// receipt transaction does not update the already initialized marker.
	if _, err := d.store.db.Exec(`CREATE TRIGGER reject_snapshot_meta BEFORE UPDATE ON meta BEGIN SELECT RAISE(ABORT, 'snapshot'); END`); err != nil {
		t.Fatal(err)
	}
	first := Item{TransferKey: "one", Path: "one.txt", Received: time.Now().UTC()}
	if err := d.appendReceiptLocked(first); err != nil || !d.receiptStoreReady {
		t.Fatalf("incremental append: %v", err)
	}
	if _, err := d.store.db.Exec(`DROP TRIGGER reject_snapshot_meta`); err != nil {
		t.Fatal(err)
	}
	if cached := d.store.cache.inbox["item:one"]; cached.position != 0 || cached.path != "one.txt" {
		t.Fatalf("missing append write cache: %+v", cached)
	}
	// A snapshot save must not revisit a just-committed receipt.
	if _, err := d.store.db.Exec(`CREATE TRIGGER reject_receipt_update BEFORE UPDATE ON inbox BEGIN SELECT RAISE(ABORT, 'receipt rewrite'); END`); err != nil {
		t.Fatal(err)
	}
	d.data.Queue[0].Status = "complete"
	if err := d.save(); err != nil {
		t.Fatalf("unchanged incremental receipt was rewritten: %v", err)
	}
	// Force a full-save failure, leaving a pending in-memory queue change.
	if _, err := d.store.db.Exec(`CREATE TRIGGER reject_job_update BEFORE UPDATE ON jobs BEGIN SELECT RAISE(ABORT, 'job write'); END`); err != nil {
		t.Fatal(err)
	}
	d.data.Queue[0].Status = "failed"
	if err := d.save(); err == nil || d.receiptStoreReady {
		t.Fatal("failed snapshot did not invalidate fast-path readiness")
	}
	if _, err := d.store.db.Exec(`DROP TRIGGER reject_job_update`); err != nil {
		t.Fatal(err)
	}
	second := Item{TransferKey: "two", Path: "two.txt", Received: time.Now().UTC()}
	if err := d.appendReceiptLocked(second); err != nil || !d.receiptStoreReady {
		t.Fatalf("full snapshot recovery: %v", err)
	}
	if err := d.store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	d.store = st
	loaded, err := st.load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded.Inbox, d.data.Inbox) || len(loaded.Queue) != 1 || loaded.Queue[0].Status != "failed" {
		t.Fatalf("reopen lost receipt or pending snapshot change: %+v", loaded)
	}
}

func TestReceiptAppendPreservesImportedLegacyDuplicates(t *testing.T) {
	dir := t.TempDir()
	legacy := db{Inbox: []Item{
		{TransferKey: "duplicate", Path: "first", Dismissed: true},
		{TransferKey: "duplicate", Path: "second"},
		{Path: "unkeyed"},
	}}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, metadataLegacyName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := &daemon{dir: dir, store: store}
	cleanupFixtureStore(t, d)
	d.data, err = store.load()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"new-one", "new-two"} {
		if err := d.appendReceiptLocked(Item{TransferKey: key, Path: key}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	d.store, err = openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := d.store.load()
	if err != nil || !reflect.DeepEqual(reopened.Inbox, d.data.Inbox) {
		t.Fatalf("legacy append changed ledger: %v %+v", err, reopened.Inbox)
	}
	if len(reopened.Inbox) != 5 || !reflect.DeepEqual(reopened.Inbox[:3], legacy.Inbox) {
		t.Fatalf("legacy duplicate/empty keys were lost or reordered: %+v", reopened.Inbox)
	}
}

func TestReceiveIncrementalReceiptFailureRollsBackPublicationAndRetries(t *testing.T) {
	if !receivePublicationAvailable() {
		t.Skip("platform does not publish native receipts")
	}
	dir := t.TempDir()
	for _, sub := range []string{"inbox", ".partial"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cert := []byte("synthetic peer certificate")
	pin := fingerprint(cert)
	d := &daemon{
		dir: dir, root: root, inbound: make(chan struct{}, 4),
		active: map[string]struct{}{},
		data:   db{Peers: map[string]Peer{"sender": {Name: "sender", Fingerprint: pin}}},
	}
	cleanupFixtureStore(t, d)
	if err := d.save(); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	const payload = "verified receipt"
	send := func(method, job, index string) *httptest.ResponseRecorder {
		t.Helper()
		body := ""
		if method == "PUT" {
			body = payload
		}
		r := httptest.NewRequest(method, "https://local/peer/v1/"+job+"-"+index, strings.NewReader(body))
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
		r.Header.Set("X-File", hex.EncodeToString([]byte("fixture.txt")))
		r.Header.Set("X-Kind", "file")
		r.Header.Set("X-Total", "16")
		r.Header.Set("X-SHA256", fingerprint([]byte(payload)))
		r.Header.Set("X-Offset", "0")
		w := httptest.NewRecorder()
		d.receive(w, r)
		return w
	}
	if w := send("PUT", id, "0"); w.Code != 201 {
		t.Fatalf("first receipt: %d %s", w.Code, w.Body.String())
	}
	if _, err := d.store.db.Exec(`CREATE TRIGGER refuse_append BEFORE INSERT ON inbox BEGIN SELECT RAISE(ABORT, 'synthetic durable write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if w := send("PUT", id, "1"); w.Code != 507 {
		t.Fatalf("failed commit returned %d %s", w.Code, w.Body.String())
	}
	target := filepath.Join("inbox", pin, id+"-1", "fixture.txt")
	if _, err := root.Stat(target); !os.IsNotExist(err) || len(d.data.Inbox) != 1 || d.receiptStoreReady {
		t.Fatalf("failed durable append left publication or receipt: %v, %+v", err, d.data.Inbox)
	}
	if _, err := d.store.db.Exec(`DROP TRIGGER refuse_append`); err != nil {
		t.Fatal(err)
	}
	if w := send("PUT", id, "1"); w.Code != 201 {
		t.Fatalf("retry: %d %s", w.Code, w.Body.String())
	}
	if w := send("HEAD", id, "1"); w.Code != 200 || w.Header().Get("X-Complete") != "1" {
		t.Fatalf("completed replay lost idempotency: %d %v", w.Code, w.Header())
	}
	if len(d.data.Inbox) != 2 {
		t.Fatalf("duplicate receipt: %+v", d.data.Inbox)
	}
	if err := d.store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	d.store = st
	d.data, err = st.load()
	d.receiptStoreReady = false
	d.receipts = receiptIndex{}
	if err != nil || len(d.data.Inbox) != 2 {
		t.Fatalf("reopen: %v %+v", err, d.data.Inbox)
	}
	if w := send("HEAD", id, "0"); w.Code != 200 || w.Header().Get("X-Complete") != "1" {
		t.Fatalf("restart lost replay proof: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	for _, item := range d.data.Inbox {
		contents, err := root.ReadFile(item.Path)
		if err != nil || string(contents) != payload {
			t.Fatalf("receipt bytes differ: %v %q", err, contents)
		}
	}
}

// Saves that leave the inbox alone skip it; any change to it is still stored.
func TestSavesAroundReceiptsKeepTheInbox(t *testing.T) {
	d := &daemon{dir: canonicalTempDir(t), data: db{Peers: map[string]Peer{}}}
	cleanupFixtureStore(t, d)
	check := func(step string) {
		t.Helper()
		if err := d.save(); err != nil {
			t.Fatal(step, err)
		}
		fresh, err := openStore(d.dir)
		if err != nil {
			t.Fatal(step, err)
		}
		defer fresh.Close()
		stored, err := fresh.load()
		if err != nil {
			t.Fatal(step, err)
		}
		if len(stored.Inbox) != len(d.data.Inbox) || len(stored.Peers) != len(d.data.Peers) || len(stored.Queue) != len(d.data.Queue) {
			t.Fatalf("%s: stored %d items, %d peers and %d jobs", step, len(stored.Inbox), len(stored.Peers), len(stored.Queue))
		}
		for i, want := range d.data.Inbox {
			if got := stored.Inbox[i]; got.TransferKey != want.TransferKey || got.Dismissed != want.Dismissed {
				t.Fatalf("%s: item %d is %+v", step, i, got)
			}
		}
		for i, want := range d.data.Queue {
			if got := stored.Queue[i]; got.ID != want.ID || got.Status != want.Status || got.Error != want.Error {
				t.Fatalf("%s: job %d is %+v", step, i, got)
			}
		}
	}
	check("empty")
	for _, key := range []string{"a", "b", "c"} {
		if err := d.appendReceiptLocked(Item{TransferKey: key, Path: key}); err != nil {
			t.Fatal(err)
		}
	}
	d.data.Peers["p"] = Peer{Name: "p"}
	check("receipts, then another change")
	d.data.Inbox[1].Dismissed = true
	d.data.Queue = []Job{{ID: "1", Status: "complete"}, {ID: "2", Status: "sending"}}
	check("a changed item")
	d.data.Queue[1].Status = "complete"
	check("changed jobs")
	d.data.Inbox = append(d.data.Inbox[:0:0], d.data.Inbox[1:]...)
	d.data.Queue = d.data.Queue[1:]
	check("removals")
}
