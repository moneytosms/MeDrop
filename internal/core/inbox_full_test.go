package core

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Somebody who has received 10000 files over the years still receives the next.
func TestFullInboxForgetsOldRecordsForTheNextFile(t *testing.T) {
	dir, external := canonicalTempDir(t), canonicalTempDir(t)
	for _, name := range []string{".partial", "inbox"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	cert := []byte("full inbox fixture")
	fp := fingerprint(cert)
	d := &daemon{dir: dir, root: root, inbound: make(chan struct{}, 4), active: map[string]struct{}{}, data: db{
		Peers:  map[string]Peer{"sender": {Name: "sender", Fingerprint: fp}},
		Config: DaemonConfig{Receiving: ReceivingSettings{DefaultDir: external, ConflictPolicy: "rename"}},
	}}
	cleanupFixtureStore(t, d)
	key := func(job string, i int) string { return fp + "-" + strings.Repeat(job, 64) + "-" + strconv.Itoa(i) }
	send := func(i int) *httptest.ResponseRecorder {
		name := "new" + strconv.Itoa(i)
		r := httptest.NewRequest("PUT", "https://local/peer/v1/"+strings.TrimPrefix(key("c", i), fp+"-"), strings.NewReader(name))
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: cert}}}
		r.Header.Set("X-File", hex.EncodeToString([]byte(name)))
		r.Header.Set("X-Kind", "file")
		r.Header.Set("X-Total", strconv.Itoa(len(name)))
		r.Header.Set("X-SHA256", fingerprint([]byte(name)))
		r.Header.Set("X-Offset", "0")
		w := httptest.NewRecorder()
		d.receive(w, r)
		return w
	}
	long := time.Now().Add(-time.Hour).UTC()
	saved := func(k string) Item {
		return Item{TransferKey: k, Name: "x", Path: filepath.Join(external, k), Kind: "file", Received: long}
	}
	unread, hidden, running, waiting := saved(key("1", 0)), saved(key("2", 0)), saved(key("3", 0)), saved(key("4", 0))
	unread.Path, hidden.Path, hidden.Dismissed = "inbox/unread", "inbox/hidden", true
	justNow := saved(key("5", 0))
	justNow.Received = time.Now().UTC()
	kept := []Item{unread, hidden, running, waiting, justNow}
	d.data.Inbox = slices.Clone(kept)
	for i := range inboxLimit - len(kept) {
		it := saved(key("a", i))
		it.Dismissed = i >= 9000 && i < 9500 // these go before older ones
		d.data.Inbox = append(d.data.Inbox, it)
	}
	if err := os.WriteFile(filepath.Join(dir, ".partial", key("3", 1)), []byte("half"), 0600); err != nil {
		t.Fatal(err)
	}
	d.incomingApprovals = map[string]incomingNotice{key("4", 1): {}}
	d.mu.Lock()
	err = d.save()
	d.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	// The old records go together with the new one or not at all.
	before := slices.Clone(d.data.Inbox)
	if _, err := d.store.db.Exec(`CREATE TRIGGER no_new BEFORE INSERT ON inbox BEGIN SELECT RAISE(ABORT, 'full disk'); END`); err != nil {
		t.Fatal(err)
	}
	if w := send(7); w.Code != 507 || !slices.Equal(d.data.Inbox, before) {
		t.Fatalf("failed save: %d, %d records", w.Code, len(d.data.Inbox))
	}
	var rows int
	if err := d.store.db.QueryRow(`SELECT count(*) FROM inbox`).Scan(&rows); err != nil || rows != inboxLimit {
		t.Fatalf("%d saved records after a failed save, %v", rows, err)
	}
	if _, err := d.store.db.Exec(`DROP TRIGGER no_new`); err != nil {
		t.Fatal(err)
	}

	for i := range 3 {
		if w := send(i); w.Code != 201 {
			t.Fatalf("file %d: %d %s", i, w.Code, w.Body)
		}
	}
	if want := inboxLimit - inboxSpare - 1 + 3; len(d.data.Inbox) != want {
		t.Fatalf("%d records, want %d", len(d.data.Inbox), want)
	}
	if !slices.Equal(d.data.Inbox[:len(kept)], kept) || d.data.Inbox[len(kept)].TransferKey != key("a", 501) {
		t.Fatal("forgot a record it had to keep")
	}
	if err := d.store.db.QueryRow(`SELECT count(*) FROM inbox`).Scan(&rows); err != nil || rows != len(d.data.Inbox) {
		t.Fatalf("%d saved records, %v", rows, err)
	}
	if w := send(1); w.Code != 200 { // repeated: known, not stored twice
		t.Fatalf("repeat: %d %s", w.Code, w.Body)
	}

	// Nothing may be forgotten, so nothing more is taken.
	d.data.Inbox, d.receipts = nil, receiptIndex{}
	for i := range inboxLimit {
		it := unread
		it.TransferKey, it.Path = key("b", i), "inbox/"+strconv.Itoa(i)
		d.data.Inbox = append(d.data.Inbox, it)
	}
	if w := send(9); w.Code != 507 || len(d.data.Inbox) != inboxLimit {
		t.Fatalf("full of unread items: %d, %d records", w.Code, len(d.data.Inbox))
	}
}
