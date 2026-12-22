package core

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInboxForwardVerifiedManagedBytes(t *testing.T) {
	a, b := startDaemonPair(t)
	payload := []byte("original file bytes")
	source := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(source, payload, 0600); err != nil {
		t.Fatal(err)
	}
	post(t, a, "/v1/send", map[string]any{"peer": "B", "paths": []string{source}}, 202)
	text := "text stays text"
	post(t, a, "/v1/send", map[string]any{"peer": "B", "text": text, "kind": "text"}, 202)
	waitInbox := func(d *testDaemon, count int) []Item {
		t.Helper()
		for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(25 * time.Millisecond) {
			code, raw := callControl(d, "GET", "/v1/inbox", nil)
			var rows []Item
			if code == 200 && json.Unmarshal(raw, &rows) == nil && len(rows) == count {
				return rows
			}
		}
		t.Fatal("missing received files")
		return nil
	}
	items := waitInbox(b, 2)
	var file Item
	for _, row := range items {
		if row.Kind == "file" {
			file = row
		}
	}
	if file.Name != "file.txt" {
		t.Fatal("no file receipt")
	}
	request := func(item Item) map[string]string {
		return map[string]string{"transfer_key": item.TransferKey, "expected_digest": item.Digest, "peer": "A", "target_fingerprint": a.status.Fingerprint}
	}
	q := request(file)
	post(t, b, "/v1/inbox/forward", map[string]string{"transfer_key": file.TransferKey, "expected_digest": strings.Repeat("f", 64), "peer": "A", "target_fingerprint": a.status.Fingerprint}, 409)
	badPin := request(file)
	badPin["target_fingerprint"] = strings.Repeat("f", 64)
	post(t, b, "/v1/inbox/forward", badPin, 409)
	withPath := request(file)
	withPath["path"] = source
	post(t, b, "/v1/inbox/forward", withPath, 400)
	body, _ := json.Marshal(q)
	unauth := *b
	unauth.token = "invalid"
	if code, _ := callControl(&unauth, "POST", "/v1/inbox/forward", body); code != 401 && code != 403 {
		t.Fatal("unauthenticated request")
	}
	if code, _ := callControl(b, "POST", "/v1/inbox/forward", append(body, []byte("{}")...)); code != 400 {
		t.Fatal("trailing JSON accepted")
	}
	path := filepath.Join(b.dir, file.Path)
	if err := os.WriteFile(path, bytes.Repeat([]byte("!"), len(payload)), 0600); err != nil {
		t.Fatal(err)
	}
	post(t, b, "/v1/inbox/forward", q, 400)
	if code, raw := callControl(b, "GET", "/v1/queue", nil); code != 200 || string(bytes.TrimSpace(raw)) != "[]" {
		t.Fatal("invalid forward queued anything")
	}
	if entries, err := os.ReadDir(filepath.Join(b.dir, ".stdin")); err != nil || len(entries) != 0 {
		t.Fatal("failed forward retained spool")
	}
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		raw := post(t, b, "/v1/inbox/forward", request(item), http.StatusAccepted)
		var receipt map[string]string
		if json.Unmarshal(raw, &receipt) != nil || len(receipt) != 1 || !spoolID(receipt["transfer_id"]) {
			t.Fatal("invalid forward receipt")
		}
	}
	for _, row := range waitInbox(a, 2) {
		want := payload
		if row.Kind == "text" {
			want = []byte(text)
		} else if row.Kind != "file" {
			t.Fatal("forward changed content kind")
		}
		got, err := os.ReadFile(filepath.Join(a.dir, row.Path))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("forwarded bytes differ")
		}
	}
	for i, row := range waitInbox(b, 2) {
		if row != items[i] {
			t.Fatal("original record changed")
		}
		want := payload
		if row.Kind == "text" {
			want = []byte(text)
		}
		got, err := os.ReadFile(filepath.Join(b.dir, row.Path))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("original bytes changed")
		}
	}
	post(t, b, "/v1/inbox/dismiss", map[string]string{"transfer_key": file.TransferKey, "expected_digest": file.Digest}, 200)
	post(t, b, "/v1/inbox/forward", q, 409)
}

func TestInboxForwardRefusesExternalAndSymlinkedSources(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "outside")
	if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, p := range []string{path, "inbox/../outside", "outside"} {
		if f, err := openManagedInboxForward(root, Item{Path: p, Size: 1}); err == nil {
			f.Close()
			t.Fatal("external path accepted")
		}
	}
	if err = os.Mkdir(filepath.Join(dir, "inbox"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(path, filepath.Join(dir, "inbox", "alias")); err != nil {
		t.Skip("symlink unavailable")
	}
	if f, err := openManagedInboxForward(root, Item{Path: filepath.Join("inbox", "alias"), Size: 1}); err == nil {
		f.Close()
		t.Fatal("symlinked source accepted")
	}
}
