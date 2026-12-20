package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func daemonFixture(t *testing.T, addr string) *App {
	t.Helper()
	d := t.TempDir()
	for key, val := range map[string]string{"control.addr": addr, "control.token": "desktop-fixture-token"} {
		if err := os.WriteFile(filepath.Join(d, key), []byte(val), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return &App{state: d}
}
func TestSnapshotAndSend(t *testing.T) {
	pin := strings.Repeat("c", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer desktop-fixture-token" {
			t.Errorf("wrong auth: %s", got)
		}
		switch r.URL.Path {
		case "/v1/status":
			if r.Method != "GET" {
				t.Error("status method")
			}
			w.Write([]byte(`{"name":"local"}`))
		case "/v1/peers", "/v1/inbox", "/v1/queue":
			w.Write([]byte("[]"))
		case "/v1/send":
			if r.Method != "POST" {
				t.Error("send method")
			}
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in["peer"] != "lab" || in["text"] != "test body" || in["target_fingerprint"] != pin || (in["kind"] != "text" && in["kind"] != "clipboard") {
				t.Errorf("bad payload: %+v", in)
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	s, err := a.Snapshot()
	if err != nil || string(s.Status) != `{"name":"local"}` {
		t.Fatalf("status=%s err=%v", s.Status, err)
	}
	if err := a.Send("lab", pin, nil, "test body"); err != nil {
		t.Fatal(err)
	}
	if err := a.Send("lab", pin, []string{"/tmp/file"}, "test body"); err == nil {
		t.Fatal("expected exclusive sources")
	}
	if err := a.Send("lab", "", nil, "test body"); err == nil {
		t.Fatal("expected missing pin rejection before request")
	}
	if err := a.SendClipboard("lab", pin, "test body"); err != nil {
		t.Fatal(err)
	}
	if err := a.SendClipboard("lab", "", "test body"); err == nil {
		t.Fatal("expected missing clipboard pin rejection before request")
	}
}
func TestNonLoopbackAndRedirectRejected(t *testing.T) {
	a := daemonFixture(t, "192.0.2.1:9898")
	if err := a.request(context.Background(), "GET", "status", nil, nil); err == nil || !strings.Contains(err.Error(), "non-loopback") {
		t.Fatalf("wrong error %v", err)
	}
	to := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("followed redirect") }))
	defer to.Close()
	from := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to.URL, 302) }))
	defer from.Close()
	a = daemonFixture(t, strings.TrimPrefix(from.URL, "http://"))
	if err := a.request(context.Background(), "GET", "status", nil, nil); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatalf("wrong error %v", err)
	}
}

func TestQueueAndPermissions(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]bool{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing local authentication")
		}
		mu.Lock()
		seen[r.URL.Path] = true
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/queue":
			var got struct{ ID, Action string }
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.ID != "example" || got.Action != "prioritize" {
				t.Errorf("queue: %+v %v", got, err)
			}
		case "/v1/peers":
			var got struct {
				Name, Address, Fingerprint string
				Endpoints                  []string
				Permissions                ReceivePermissions
				RequireExisting            bool `json:"require_existing"`
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.Name != "lab" || got.Fingerprint != "pin" || len(got.Endpoints) != 0 || got.Address != "" || !got.Permissions.Files || got.Permissions.Clipboard || !got.RequireExisting {
				t.Errorf("permissions: %+v %v", got, err)
			}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if err := a.QueueAction("example", "delete"); err == nil {
		t.Fatal("unsupported queue action passed")
	}
	if err := a.QueueAction("example", "prioritize"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetPeerPermissions("lab", "pin", ReceivePermissions{Files: true}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !seen["/v1/queue"] || !seen["/v1/peers"] {
		t.Fatal("expected both requests")
	}
}

func TestClipboardSessionDefaultsAndStop(t *testing.T) {
	a := &App{}
	read := func() (string, error) { t.Fatal("read while disabled"); return "", nil }
	if err := a.forwardClipboard(read); err != nil {
		t.Fatal(err)
	}
	if err := a.clip.start("fixture", strings.Repeat("a", 64), "current"); err != nil {
		t.Fatal(err)
	}
	if a.clip.remember("current") || !a.clip.remember("next") || a.clip.remember("next") {
		t.Fatal("baseline or recent duplicate was not suppressed")
	}
	a.StopClipboardForwarding()
	if err := a.forwardClipboard(read); err != nil {
		t.Fatal(err)
	}
}

func TestExportVerifiedInboxDoesNotReplaceOrFollowLink(t *testing.T) {
	const hash = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/inbox" {
			t.Error(r.URL.Path)
		}
		w.Write([]byte(`[{"path":"inbox/received.bin","size":5,"digest":"` + hash + `"}]`))
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	inbox := filepath.Join(a.state, "inbox")
	if err := os.Mkdir(inbox, 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(inbox, "received.bin")
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(original, "hello")
	item, err := a.exportRecord("inbox/received.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.exportRecord("inbox/unknown"); err == nil {
		t.Fatal("unlisted source accepted")
	}
	target := filepath.Join(t.TempDir(), "saved.bin")
	if err := a.exportInbox(item, target); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "hello" {
		t.Fatalf("bad export %q", got)
	}
	if err := a.exportInbox(item, target); err == nil {
		t.Fatal("overwrote destination")
	}
	altered := filepath.Join(filepath.Dir(target), "altered")
	write(original, "wrong")
	if err := a.exportInbox(item, altered); err == nil {
		t.Fatal("unverified bytes accepted")
	}
	if _, err := os.Stat(altered); !os.IsNotExist(err) {
		t.Fatalf("partial file visible: %v", err)
	}
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, original); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := a.exportInbox(item, altered); err == nil {
		t.Fatal("symlink source accepted")
	}
}

func TestPeerBookAndExplicitOfferUseSelectedPin(t *testing.T) {
	pin := strings.Repeat("a", 64)
	calls := 0
	receiptID := strings.Repeat("B", 26)
	cancels := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method == "GET" {
			if r.URL.Path != "/v1/peer-book" {
				t.Errorf("unexpected path %s", r.URL.Path)
			}
			w.Write([]byte(`{"favorites":["lab"],"groups":{"Home":["lab"]}}`))
			return
		}
		var p map[string]string
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/v1/clipboard/cancel" && p["target_fingerprint"] != pin {
			t.Error("missing selected pin")
		}
		switch r.URL.Path {
		case "/v1/peer-book":
			if p["peer"] != "lab" || p["action"] != "unfavorite" {
				t.Error("incorrect favorite edit")
			}
		case "/v1/clipboard/offer":
			if p["peer"] != "lab" || p["text"] != "sample" {
				t.Error("incorrect explicit offer")
			}
			w.Write([]byte(`{"offer_id":"` + receiptID + `","expires":"2026-12-31T12:10:00Z"}`))
		case "/v1/clipboard/cancel":
			if len(p) != 1 || p["offer_id"] != receiptID {
				t.Error("incorrect cancellation target")
			}
			cancels++
			fmt.Fprintf(w, `{"cancelled":%t}`, cancels == 1)
		case "/v1/clipboard/pull":
			if p["peer"] != "lab" || p["text"] != "" {
				t.Error("incorrect pull")
			}
			w.Write([]byte(`{"text":"<b>sample</b>"}`))
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if _, err := a.OfferClipboard("lab", "unverified", "sample"); err == nil {
		t.Fatal("accepted missing pin")
	}
	b, err := a.PeerBook()
	if err != nil || len(b.Favorites) != 1 || len(b.Groups["Home"]) != 1 {
		t.Fatalf("book=%#v err=%v", b, err)
	}
	if err := a.SetFavorite("lab", pin, false); err != nil {
		t.Fatal(err)
	}
	receipt, err := a.OfferClipboard("lab", pin, "sample")
	if err != nil || receipt.OfferID != receiptID || receipt.Expires.IsZero() {
		t.Fatalf("receipt=%#v err=%v", receipt, err)
	}
	if _, err := a.CancelClipboardOffer("invalid"); err == nil {
		t.Fatal("accepted invalid receipt")
	}
	for _, want := range []bool{true, false} {
		if got, err := a.CancelClipboardOffer(receipt.OfferID); got != want || err != nil {
			t.Fatalf("cancelled=%t want=%t err=%v", got, want, err)
		}
	}
	body, err := a.PullClipboard("lab", pin)
	if err != nil || body != "<b>sample</b>" {
		t.Fatalf("body=%q err=%v", body, err)
	}
	if calls != 6 {
		t.Fatalf("unexpected calls: %d", calls)
	}
}
