package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unicode/utf8"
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

func TestClipboardDraftSourceDefaultsAndStop(t *testing.T) {
	pin := strings.Repeat("a", 64)
	var statusCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/clipboard/auto" {
			t.Error("unexpected source request")
			w.WriteHeader(400)
			return
		}
		statusCalls.Add(1)
		_, _ = io.WriteString(w, `{"auto_sync":true,"paused":false,"target_eligible":true,"explicit_text_source":true,"peer":"fixture","fingerprint":"`+pin+`"}`)
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if a.StartClipboardForwarding("fixture", pin) == nil || a.PollClipboardForwarding() == nil || statusCalls.Load() != 0 {
		t.Fatal("legacy ambient source not closed")
	}
	if _, err := a.OfferCopiedDraft("", "not authorized"); err == nil || statusCalls.Load() != 0 {
		t.Fatal("received draft without explicit session")
	}
	if _, err := a.StartDraftClipboardForwarding("fixture", strings.Repeat("b", 64)); err == nil {
		t.Fatal("stale target selected")
	}
	id, err := a.StartDraftClipboardForwarding("fixture", pin)
	if err != nil || id == "" {
		t.Fatal("explicit source failed")
	}
	a.StopDraftClipboardForwarding("not-current")
	if a.clip.id != id {
		t.Fatal("stale stop cleared a different source")
	}
	a.StopDraftClipboardForwarding(id)
	if _, err := a.OfferCopiedDraft(id, "stale draft"); err == nil || a.clip.id != "" || statusCalls.Load() != 2 {
		t.Fatal("stopped draft source accepted input")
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

func TestSyncBridgeContracts(t *testing.T) {
	pin := strings.Repeat("d", 64)
	watchID := strings.Repeat("e", 64)
	var mu sync.Mutex
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Errorf("wrong auth: %s", r.Header.Get("Authorization"))
		}
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/sync/grants":
			fmt.Fprintf(w, `[{"name":"docs","peer":"Right","root":"/tmp/docs","fingerprint":"%s","revision":"rev1"}]`, pin)
		case "POST /v1/sync/grants":
			var in map[string]string
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in["name"] != "docs" || in["peer"] != "Right" || in["root"] != "/tmp/source" {
				t.Errorf("bad grant payload: %+v", in)
			}
			fmt.Fprintf(w, `{"name":"docs","peer":"Right","root":"/tmp/source","fingerprint":"%s","revision":"rev2"}`, pin)
		case "DELETE /v1/sync/grants/docs":
			w.Write([]byte(`{"ok":true}`))
		case "GET /v1/sync/watches":
			fmt.Fprintf(w, `[{"id":"%s","peer":"Right","grant":"docs","source":"/tmp/source","interval_seconds":120,"paused":false}]`, watchID)
		case "POST /v1/sync/watches":
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			action, _ := in["action"].(string)
			switch action {
			case "add":
				if in["peer"] != "Right" || in["grant"] != "docs" || in["source"] != "/tmp/source" || in["interval_seconds"] != float64(120) {
					t.Errorf("bad watch add: %+v", in)
				}
				fmt.Fprintf(w, `{"id":"%s","peer":"Right","grant":"docs","source":"/tmp/source","interval_seconds":120}`, watchID)
			case "pause", "resume", "remove":
				if in["id"] != watchID {
					t.Errorf("bad watch action target: %+v", in)
				}
				w.Write([]byte(`{"id":"` + watchID + `"}`))
			default:
				t.Errorf("unexpected watch action: %+v", in)
			}
		case "POST /v1/sync":
			var in map[string]any
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Error(err)
			}
			if in["peer"] != "Right" || in["grant"] != "docs" || in["source"] != "/tmp/source" {
				t.Errorf("bad sync payload: %+v", in)
			}
			if in["dry_run"] == true {
				w.Write([]byte(`{"files":[{"path":"a.txt","status":"create","bytes":5},{"path":"b.txt","status":"unchanged","bytes":0}],"bytes":5}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"files":[{"path":"a.txt","status":"create","bytes":5}],"bytes":0,"error":"commit rejected: destination changed"}`))
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	grants, err := a.SyncGrants()
	if err != nil || len(grants) != 1 || grants[0].Name != "docs" || grants[0].Root != "/tmp/docs" {
		t.Fatalf("grants=%+v err=%v", grants, err)
	}
	if _, err := a.AddSyncGrant("bad/name", "Right", "/tmp/source"); err == nil {
		t.Fatal("accepted invalid grant name")
	}
	if _, err := a.AddSyncGrant("docs", "Right", "relative/path"); err == nil {
		t.Fatal("accepted relative grant root")
	}
	if _, err := a.AddSyncGrant("docs", "", "/tmp/source"); err == nil {
		t.Fatal("accepted missing peer")
	}
	grant, err := a.AddSyncGrant("docs", "Right", "/tmp/source")
	if err != nil || grant.Revision != "rev2" || grant.Fingerprint != pin {
		t.Fatalf("grant=%+v err=%v", grant, err)
	}
	if err := a.RevokeSyncGrant("../docs"); err == nil {
		t.Fatal("accepted invalid revoke name")
	}
	if err := a.RevokeSyncGrant("docs"); err != nil {
		t.Fatal(err)
	}
	watches, err := a.SyncWatches()
	if err != nil || len(watches) != 1 || watches[0].ID != watchID || watches[0].Interval != 120 {
		t.Fatalf("watches=%+v err=%v", watches, err)
	}
	if _, err := a.AddSyncWatch("Right", "docs", "/tmp/source", 30); err == nil {
		t.Fatal("accepted too-short interval")
	}
	if _, err := a.AddSyncWatch("Right", "docs", "/tmp/source", 86401); err == nil {
		t.Fatal("accepted too-long interval")
	}
	if _, err := a.AddSyncWatch("Right", "../docs", "/tmp/source", 120); err == nil {
		t.Fatal("accepted invalid watch grant")
	}
	if _, err := a.AddSyncWatch("Right", "docs", "relative", 120); err == nil {
		t.Fatal("accepted relative watch source")
	}
	watch, err := a.AddSyncWatch("Right", "docs", "/tmp/source", 120)
	if err != nil || watch.ID != watchID {
		t.Fatalf("watch=%+v err=%v", watch, err)
	}
	if _, err := a.SyncWatchAction("short", "pause"); err == nil {
		t.Fatal("accepted invalid watch id")
	}
	if _, err := a.SyncWatchAction(watchID, "delete"); err == nil {
		t.Fatal("accepted unsupported watch action")
	}
	for _, action := range []string{"pause", "resume", "remove"} {
		if out, err := a.SyncWatchAction(watchID, action); err != nil || out.ID != watchID {
			t.Fatalf("watch %s: %+v %v", action, out, err)
		}
	}
	if _, err := a.RunSync("Right", "docs", "relative", true); err == nil {
		t.Fatal("accepted relative sync source")
	}
	if _, err := a.RunSync("Right", "../docs", "/tmp/source", true); err == nil {
		t.Fatal("accepted invalid sync grant")
	}
	dry, err := a.RunSync("Right", "docs", "/tmp/source", true)
	if err != nil || len(dry.Files) != 2 || dry.Bytes != 5 || dry.Files[0].Status != "create" {
		t.Fatalf("dry run=%+v err=%v", dry, err)
	}
	applied, err := a.RunSync("Right", "docs", "/tmp/source", false)
	if err == nil || !strings.Contains(err.Error(), "destination changed") {
		t.Fatalf("apply error = %v", err)
	}
	if len(applied.Files) != 1 || applied.Files[0].Path != "a.txt" {
		t.Fatalf("apply result = %+v", applied)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 {
		t.Fatal("no requests recorded")
	}
}

func TestConfigBridgeValidationAndPersistence(t *testing.T) {
	var mu sync.Mutex
	postCount := 0
	var lastBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/config" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing authentication")
		}
		switch r.Method {
		case http.MethodGet:
			w.Write([]byte(`{"receiving":{"conflict_policy":"reject","default_dir":"","preserve_times":false,"preserve_permissions":false},"per_peer":{"Right":{"receiving_dir":"/tmp/right"}}}`))
		case http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			mu.Lock()
			postCount++
			lastBody = string(raw)
			mu.Unlock()
			w.Write([]byte(`{"ok":true}`))
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	cfg, err := a.GetConfig()
	if err != nil || cfg.Receiving.ConflictPolicy != "reject" || cfg.Receiving.DefaultDir != "" || cfg.PerPeer["Right"].ReceivingDir != "/tmp/right" {
		t.Fatalf("config=%+v err=%v", cfg, err)
	}
	valid := []string{
		`{"receiving":{"conflict_policy":"rename","default_dir":"/tmp/received","preserve_times":true,"preserve_permissions":true}}`,
		`{"per_peer":{"Right":{"receiving_dir":"/tmp/peers/right"}}}`,
		`{"receiving":{"conflict_policy":"compare"},"per_peer":{"Right":{"receiving_dir":""}}}`,
	}
	for i, partial := range valid {
		if err := a.UpdateConfig(partial); err != nil {
			t.Fatalf("valid update %d rejected: %v", i, err)
		}
		mu.Lock()
		if lastBody != partial {
			t.Fatalf("posted %q, want %q", lastBody, partial)
		}
		mu.Unlock()
	}
	before := postCount
	invalid := []string{
		``, ` `, `null`, `[]`, `"text"`, `{}`, `{"unknown":1}`, `{"receiving":{}}`, `{"receiving":null}`,
		`{"receiving":{"conflict_policy":"destroy"}}`, `{"receiving":{"conflict_policy":null}}`,
		`{"receiving":{"default_dir":"relative/path"}}`, `{"receiving":{"default_dir":null}}`,
		"{\"receiving\":{\"default_dir\":\"/tmp/a\\nb\"}}", `{"receiving":{"preserve_times":"yes"}}`,
		`{"receiving":{"preserve_times":null}}`, `{"receiving":{"other":true}}`, `{"per_peer":{}}`,
		`{"per_peer":{"":{"receiving_dir":"/tmp/x"}}}`, `{"per_peer":{"Right":null}}`,
		`{"per_peer":{"Right":{"receiving_dir":"relative"}}}`, `{"per_peer":{"Right":{"other":"/tmp/x"}}}`,
		`{"receiving":{"conflict_policy":"skip"}} trailing`, strings.Repeat(" ", 70<<10) + "{}",
	}
	mu.Lock()
	before = postCount
	mu.Unlock()
	for _, partial := range invalid {
		if err := a.UpdateConfig(partial); err == nil {
			t.Errorf("invalid update accepted: %q", partial)
		}
	}
	mu.Lock()
	if postCount != before {
		t.Fatalf("invalid updates reached daemon: %d -> %d", before, postCount)
	}
	mu.Unlock()

	notFound := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer notFound.Close()
	other := daemonFixture(t, strings.TrimPrefix(notFound.URL, "http://"))
	if _, err := other.GetConfig(); err == nil || !strings.Contains(err.Error(), "does not provide receiving settings") {
		t.Fatalf("404 get error = %v", err)
	}
	if err := other.UpdateConfig(`{"receiving":{"conflict_policy":"skip"}}`); err == nil || !strings.Contains(err.Error(), "does not provide receiving settings") {
		t.Fatalf("404 update error = %v", err)
	}
	badRequest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid conflict policy\nsecond line", http.StatusBadRequest)
	}))
	defer badRequest.Close()
	third := daemonFixture(t, strings.TrimPrefix(badRequest.URL, "http://"))
	if err := third.UpdateConfig(`{"receiving":{"conflict_policy":"skip"}}`); err == nil || !strings.Contains(err.Error(), "HTTP 400") || !strings.Contains(err.Error(), "invalid conflict policy second line") {
		t.Fatalf("400 detail error = %v", err)
	}
}

func TestDiagnosticsUsesStatusAndPeers(t *testing.T) {
	oldLook := desktopLookPath
	oldOS, oldArch := desktopGOOS, desktopGOARCH
	defer func() { desktopLookPath = oldLook; desktopGOOS, desktopGOARCH = oldOS, oldArch }()
	desktopGOOS, desktopGOARCH = "linux", "arm64"
	desktopLookPath = func(tool string) (string, error) {
		if tool == "rsync" || tool == "xdg-open" {
			return "/usr/bin/" + tool, nil
		}
		return "", fmt.Errorf("not found: %s", tool)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing authentication")
		}
		switch r.URL.Path {
		case "/v1/status":
			w.Write([]byte(`{"name":"local","address":"127.0.0.1:42000","fingerprint":"` + strings.Repeat("f", 64) + `","version":"9.9.9"}`))
		case "/v1/peers":
			w.Write([]byte(`[{"name":"Lab","address":"10.0.0.2:42000","fingerprint":"pin1","endpoints":["192.168.1.5:42000"]},{"name":"Bare","address":"10.0.0.3:42000","fingerprint":"pin2"}]`))
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	diag, err := a.Diagnostics()
	if err != nil {
		t.Fatal(err)
	}
	if !diag.DaemonReachable || diag.DaemonError != "" || diag.Status.Address != "127.0.0.1:42000" || diag.Status.Name != "local" || diag.Status.Fingerprint != strings.Repeat("f", 64) {
		t.Fatalf("unexpected status diagnostics: %+v", diag)
	}
	if diag.AppVersion != desktopVersion || diag.DaemonVersion != "9.9.9" || diag.StateDir != a.state || diag.OS != "linux" || diag.Arch != "arm64" {
		t.Fatalf("unexpected local diagnostics: %+v", diag)
	}
	if len(diag.Peers) != 2 || diag.Peers[0].Endpoints[0] != "192.168.1.5:42000" || diag.Peers[1].Endpoints == nil || len(diag.Peers[1].Endpoints) != 0 {
		t.Fatalf("unexpected peer routes: %+v", diag.Peers)
	}
	if !diag.OptionalTools["rsync"] || diag.OptionalTools["scp"] || len(diag.OptionalTools) != len(doctorTools) {
		t.Fatalf("unexpected tools: %+v", diag.OptionalTools)
	}
	empty := &App{state: t.TempDir()}
	offline, err := empty.Diagnostics()
	if err != nil || offline.DaemonReachable || offline.DaemonError == "" || offline.Peers == nil || len(offline.OptionalTools) == 0 {
		t.Fatalf("offline diagnostics: %+v %v", offline, err)
	}
	brokenPeers := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/status" {
			w.Write([]byte(`{"name":"local"}`))
			return
		}
		http.Error(w, "peers failed", http.StatusInternalServerError)
	}))
	defer brokenPeers.Close()
	partial := daemonFixture(t, strings.TrimPrefix(brokenPeers.URL, "http://"))
	pd, err := partial.Diagnostics()
	if err != nil || !pd.DaemonReachable || !strings.Contains(pd.DaemonError, "Peer routes unavailable") {
		t.Fatalf("partial diagnostics: %+v %v", pd, err)
	}
}

// Windows puts the text in XML and Linux reads it as markup. A stranger picks
// the name that LocalSend shows.
func TestNotificationNameIsNotMarkup(t *testing.T) {
	for _, name := range []string{`]]></text><image src="\\\\10.0.0.9\a"/><text><![CDATA[`, `<a href="http://10.0.0.9">Mum</a>`} {
		if got, ok := cleanNotificationText(name, 60); !ok || strings.ContainsAny(got, "<>") {
			t.Fatalf("%q", got)
		}
	}
}

func TestNotificationPlansAndInjectionSafety(t *testing.T) {
	evil := "Hello\"; rm -rf / # $(touch /tmp/x)\n\tsecond"
	plans := map[string]commandPlan{}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		plan, err := notificationPlan(goos, "Title\tone", evil)
		if err != nil {
			t.Fatalf("%s plan: %v", goos, err)
		}
		plans[goos] = plan
		for _, arg := range append(append([]string{}, plan.Args...), plan.Env...) {
			if strings.ContainsAny(arg, "\n\r\t\x00") {
				t.Errorf("%s argument contains control character: %q", goos, arg)
			}
		}
	}
	darwin := plans["darwin"]
	if darwin.Name != "osascript" || len(darwin.Args) != 8 || darwin.Args[6] != "Title one" || darwin.Args[7] != `Hello"; rm -rf / # $(touch /tmp/x) second` {
		t.Fatalf("unexpected darwin plan: %+v", darwin)
	}
	for _, script := range darwin.Args[:6] {
		if strings.Contains(script, "Hello") || strings.Contains(script, "Title one") {
			t.Fatalf("text interpolated into AppleScript source: %q", script)
		}
	}
	linux := plans["linux"]
	if linux.Name != "notify-send" || linux.Args[0] != "--app-name=MeDrop" || linux.Args[1] != "--" || linux.Args[2] != "Title one" || len(linux.Args) != 4 {
		t.Fatalf("unexpected linux plan: %+v", linux)
	}
	windows := plans["windows"]
	if windows.Name != "powershell.exe" {
		t.Fatalf("unexpected windows command: %+v", windows)
	}
	for _, arg := range windows.Args {
		if strings.Contains(arg, "rm -rf") || strings.Contains(arg, "Title one") {
			t.Fatalf("text interpolated into PowerShell source: %q", arg)
		}
	}
	if len(windows.Env) != 2 || windows.Env[0] != `DEVICE_SHARE_NOTIFY_TITLE=Title one` || !strings.HasPrefix(windows.Env[1], "DEVICE_SHARE_NOTIFY_BODY=Hello") {
		t.Fatalf("unexpected windows env: %+v", windows.Env)
	}
	for _, bad := range [][]string{{"", "body"}, {"   ", "body"}, {"title", ""}, {"ti\x00tle", "body"}, {string([]byte{0xff}), "body"}, {"title", "\x00body"}} {
		if _, err := notificationPlan("darwin", bad[0], bad[1]); err == nil {
			t.Errorf("accepted invalid notification: %q %q", bad[0], bad[1])
		}
	}
	if _, err := notificationPlan("plan9", "title", "body"); err == nil {
		t.Fatal("accepted unsupported platform")
	}
	long, err := notificationPlan("linux", strings.Repeat("t", 300), strings.Repeat("b", 500))
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(long.Args[2]); n > 100 || !strings.HasSuffix(long.Args[2], "…") {
		t.Fatalf("title not bounded: %d %q", n, long.Args[2])
	}
	if n := utf8.RuneCountInString(long.Args[3]); n > 320 || !strings.HasSuffix(long.Args[3], "…") {
		t.Fatalf("body not bounded: %d", n)
	}

	oldGOOS := desktopGOOS
	oldRunner := notifyRunner
	defer func() { desktopGOOS = oldGOOS; notifyRunner = oldRunner }()
	desktopGOOS = "darwin"
	var captured commandPlan
	notifyRunner = func(plan commandPlan) error { captured = plan; return nil }
	a := &App{}
	if err := a.Notify("Incoming", "Received file"); err != nil {
		t.Fatal(err)
	}
	if captured.Name != "osascript" || captured.Args[len(captured.Args)-2] != "Incoming" || captured.Args[len(captured.Args)-1] != "Received file" {
		t.Fatalf("unexpected captured plan: %+v", captured)
	}
	notifyRunner = func(commandPlan) error { return fmt.Errorf("spawn failed") }
	if err := a.Notify("Incoming", "Received file"); err == nil || !strings.Contains(err.Error(), "could not start the desktop notifier") {
		t.Fatalf("runner failure error = %v", err)
	}
}

func TestRevealInboxValidationAndCommand(t *testing.T) {
	const hash = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/inbox" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		w.Write([]byte(`[{"path":"inbox/received.bin","size":5,"digest":"` + hash + `"},{"path":"inbox/link","size":5,"digest":"` + hash + `"},{"path":"inbox/sub/file","size":5,"digest":"` + hash + `"},{"path":"inbox/../outside","size":5,"digest":"` + hash + `"}]`))
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	inbox := filepath.Join(a.state, "inbox")
	if err := os.MkdirAll(filepath.Join(inbox, "sub"), 0700); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(inbox, "received.bin")
	if err := os.WriteFile(original, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(inbox, "link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(inbox, "escape")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	oldRunner := revealRunner
	oldGOOS := desktopGOOS
	defer func() { revealRunner = oldRunner; desktopGOOS = oldGOOS }()
	desktopGOOS = "darwin"
	var calls []commandPlan
	revealRunner = func(plan commandPlan) error { calls = append(calls, plan); return nil }
	if err := a.RevealInbox("inbox/received.bin"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Name != "open" || len(calls[0].Args) != 2 || calls[0].Args[0] != "-R" || calls[0].Args[1] != filepath.Join(inbox, "received.bin") {
		t.Fatalf("unexpected reveal commands: %+v", calls)
	}
	for _, bad := range []string{"/etc/passwd", "inbox/../outside", "inbox/unknown", "inbox/link", "inbox/sub/file", "inbox/escape/secret.txt", "received.bin", ""} {
		if err := a.RevealInbox(bad); err == nil {
			t.Errorf("revealed rejected path %q", bad)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("rejected paths invoked opener: %+v", calls)
	}
	if err := a.RevealInbox("inbox/sub/file"); err == nil {
		t.Fatal("missing file accepted")
	}
	revealRunner = func(commandPlan) error { return fmt.Errorf("opener missing") }
	if err := a.RevealInbox("inbox/received.bin"); err == nil || !strings.Contains(err.Error(), "could not open the file manager") {
		t.Fatalf("opener failure error = %v", err)
	}

	abs := filepath.Join(t.TempDir(), "item.txt")
	for _, tc := range []struct {
		goos string
		name string
		arg  string
	}{
		{"darwin", "open", "-R"},
		{"windows", "explorer.exe", "/select,"},
	} {
		plan, err := revealPlan(tc.goos, abs)
		if err != nil {
			t.Fatalf("%s plan: %v", tc.goos, err)
		}
		if plan.Name != tc.name || len(plan.Args) != 2 || plan.Args[0] != tc.arg || plan.Args[1] != abs {
			t.Fatalf("%s plan = %+v", tc.goos, plan)
		}
	}
	linuxPlan, err := revealPlan("linux", abs)
	if err != nil || linuxPlan.Name != "xdg-open" || len(linuxPlan.Args) != 1 || linuxPlan.Args[0] != filepath.Dir(abs) {
		t.Fatalf("linux plan = %+v err=%v", linuxPlan, err)
	}
	for _, bad := range []struct{ goos, path string }{{"plan9", abs}, {"darwin", "relative"}, {"darwin", abs + "\n"}, {"darwin", abs + "\x00"}, {"windows", `/tmp/a"b`}} {
		if _, err := revealPlan(bad.goos, bad.path); err == nil {
			t.Errorf("accepted reveal plan %+v", bad)
		}
	}
}

func TestAutostartTempHomeAndRendering(t *testing.T) {
	oldRunner := autostartRunner
	oldGOOS := desktopGOOS
	defer func() { autostartRunner = oldRunner; desktopGOOS = oldGOOS }()

	home := t.TempDir()
	state := filepath.Join(t.TempDir(), "state dir")
	a := &App{state: state, home: home}
	desktopGOOS = "darwin"
	status, err := a.GetAutostart()
	if err != nil || !status.Supported || status.Installed || !strings.HasSuffix(status.Path, filepath.Join("Library", "LaunchAgents", "dev.deviceshare.desktop.plist")) {
		t.Fatalf("initial status: %+v %v", status, err)
	}
	if _, err := os.Stat(status.Path); !os.IsNotExist(err) {
		t.Fatalf("status inspection created a file: %v", err)
	}
	if err := a.InstallAutostart(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(status.Path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("installed entry: %+v %v", info, err)
	}
	content, err := os.ReadFile(status.Path)
	if err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	if abs, err := filepath.Abs(exe); err == nil {
		exe = abs
	}
	text := string(content)
	if !strings.Contains(text, autostartMarker) ||
		!strings.Contains(text, "<key>Label</key><string>dev.deviceshare.desktop</string>") ||
		!strings.Contains(text, "<key>AssociatedBundleIdentifiers</key>\n  <array>\n    <string>dev.deviceshare.desktop</string>\n  </array>") ||
		!strings.Contains(text, "<string>"+exe+"</string>") ||
		!strings.Contains(text, "<string>--state</string>") ||
		!strings.Contains(text, "<string>"+state+"</string>") ||
		!strings.Contains(text, "<key>RunAtLoad</key><true/>") {
		t.Fatalf("unexpected LaunchAgent content:\n%s", text)
	}
	if status, err := a.GetAutostart(); err != nil || !status.Installed {
		t.Fatalf("installed status: %+v %v", status, err)
	}
	if err := a.InstallAutostart(); err != nil {
		t.Fatalf("idempotent install: %v", err)
	}
	if err := a.RemoveAutostart(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(status.Path); !os.IsNotExist(err) {
		t.Fatalf("entry remained after removal: %v", err)
	}
	if err := a.RemoveAutostart(); err != nil {
		t.Fatalf("removing absent entry: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(status.Path), 0700); err != nil {
		t.Fatal(err)
	}
	foreign := "user managed launch entry\n"
	if err := os.WriteFile(status.Path, []byte(foreign), 0600); err != nil {
		t.Fatal(err)
	}
	if st, err := a.GetAutostart(); err != nil || st.Installed {
		t.Fatalf("foreign file reported installed: %+v %v", st, err)
	}
	if err := a.InstallAutostart(); err == nil || !strings.Contains(err.Error(), "not created by this app") {
		t.Fatalf("foreign overwrite error = %v", err)
	}
	if err := a.RemoveAutostart(); err == nil || !strings.Contains(err.Error(), "not created by this app") {
		t.Fatalf("foreign remove error = %v", err)
	}
	if got, _ := os.ReadFile(status.Path); string(got) != foreign {
		t.Fatal("foreign autostart entry was modified")
	}
	if err := os.Remove(status.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), status.Path); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := a.InstallAutostart(); err == nil || !strings.Contains(err.Error(), "non-regular") {
		t.Fatalf("symlink install error = %v", err)
	}
	if err := a.RemoveAutostart(); err == nil || !strings.Contains(err.Error(), "not created by this app") {
		t.Fatalf("symlink remove error = %v", err)
	}

	plist, err := renderLaunchAgent("/Applications/A&B<C>/DeviceShare", []string{"--state", "/tmp/a&b"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plist), "<string>/Applications/A&amp;B&lt;C&gt;/DeviceShare</string>") || !strings.Contains(string(plist), "<string>/tmp/a&amp;b</string>") {
		t.Fatalf("plist was not XML escaped:\n%s", plist)
	}
	if got := desktopExecArg(`a b%c"$d\` + "`"); got != `"a b%%c\"\$d\\`+"\\`"+`"` {
		t.Fatalf("desktop Exec quoting = %q", got)
	}
	linuxHome := t.TempDir()
	desktopGOOS = "linux"
	linuxApp := &App{state: state, home: linuxHome}
	if err := linuxApp.InstallAutostart(); err != nil {
		t.Fatal(err)
	}
	desktopPath := filepath.Join(linuxHome, ".config", "autostart", "medrop.desktop")
	desktopFile, err := os.ReadFile(desktopPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(desktopFile), "Exec=\""+exe+"\" \"--state\" \""+state+"\"") || !strings.Contains(string(desktopFile), "Name=MeDrop\n") || !strings.Contains(string(desktopFile), autostartMarker) || !strings.Contains(string(desktopFile), "X-GNOME-Autostart-enabled=true") {
		t.Fatalf("unexpected desktop entry:\n%s", desktopFile)
	}
	if err := linuxApp.RemoveAutostart(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(desktopPath); !os.IsNotExist(err) {
		t.Fatal("linux autostart entry was not removed")
	}

	windowsHome := t.TempDir()
	desktopGOOS = "windows"
	winApp := &App{state: state, home: windowsHome}
	var winPlans []commandPlan
	autostartRunner = func(plan commandPlan) error { winPlans = append(winPlans, plan); return nil }
	winStatus, err := winApp.GetAutostart()
	if err != nil || !winStatus.Supported {
		t.Fatalf("windows status: %+v %v", winStatus, err)
	}
	expectedLink := filepath.Join(windowsHome, "AppData", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "MeDrop.lnk")
	if winStatus.Path != expectedLink {
		t.Fatalf("windows path = %q", winStatus.Path)
	}
	if err := winApp.InstallAutostart(); err != nil {
		t.Fatal(err)
	}
	if len(winPlans) != 1 || winPlans[0].Name != "powershell.exe" || !strings.Contains(strings.Join(winPlans[0].Args, " "), "CreateShortcut") {
		t.Fatalf("windows install plan: %+v", winPlans)
	}
	joined := strings.Join(winPlans[0].Args, " ") + " " + strings.Join(winPlans[0].Env, " ")
	if strings.Contains(strings.Join(winPlans[0].Args, " "), exe) || strings.Contains(strings.Join(winPlans[0].Args, " "), state) {
		t.Fatalf("windows install interpolated paths into script args: %+v", winPlans[0])
	}
	env := strings.Join(winPlans[0].Env, "\n")
	if !strings.Contains(env, "DEVICE_SHARE_AUTOSTART_LINK="+expectedLink) || !strings.Contains(env, "DEVICE_SHARE_AUTOSTART_TARGET="+exe) || !strings.Contains(env, "DEVICE_SHARE_AUTOSTART_ARGS=--state "+windowsQuoteArg(state)) {
		t.Fatalf("windows install env = %s (joined %s)", env, joined)
	}
	if err := os.MkdirAll(filepath.Dir(expectedLink), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(expectedLink, []byte("shortcut placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	if st, err := winApp.GetAutostart(); err != nil || !st.Installed {
		t.Fatalf("windows installed status: %+v %v", st, err)
	}
	if err := winApp.RemoveAutostart(); err != nil {
		t.Fatal(err)
	}
	if len(winPlans) != 2 || !strings.Contains(strings.Join(winPlans[1].Args, " "), "Remove-Item") || !strings.Contains(strings.Join(winPlans[1].Env, "\n"), "DEVICE_SHARE_AUTOSTART_TARGET="+exe) {
		t.Fatalf("windows remove plan: %+v", winPlans)
	}
	autostartRunner = func(commandPlan) error { return fmt.Errorf("powershell unavailable") }
	if err := winApp.RemoveAutostart(); err == nil || !strings.Contains(err.Error(), "could not remove the startup shortcut") {
		t.Fatalf("windows remove failure = %v", err)
	}
	_ = os.Remove(expectedLink)

	desktopGOOS = "plan9"
	unsupported := &App{state: state, home: home}
	if st, err := unsupported.GetAutostart(); err != nil || st.Supported || st.Message == "" {
		t.Fatalf("unsupported status: %+v %v", st, err)
	}
	if err := unsupported.InstallAutostart(); err == nil {
		t.Fatal("installed autostart on unsupported platform")
	}
	if st, err := (&App{}).GetAutostart(); err == nil && st.Supported {
		t.Fatalf("empty home reported supported: %+v", st)
	}
	for _, bad := range []struct {
		exe  string
		args []string
	}{{"relative/exe", nil}, {"/ok/exe", []string{"--state", "bad\narg"}}, {"/ok/\x00exe", nil}, {"", nil}} {
		if err := validAutostartTarget(bad.exe, bad.args); err == nil {
			t.Errorf("accepted invalid target %q %v", bad.exe, bad.args)
		}
	}
	if got := windowsQuoteArg(`C:\Program Files\Device Share\`); got != `"C:\Program Files\Device Share\\"` {
		t.Fatalf("windows quoting = %q", got)
	}
}

func TestAutostartMigratesLegacyEntriesWithoutDuplicates(t *testing.T) {
	oldGOOS := desktopGOOS
	defer func() { desktopGOOS = oldGOOS }()

	t.Run("darwin owned legacy replaced", func(t *testing.T) {
		desktopGOOS = "darwin"
		home := t.TempDir()
		a := &App{state: filepath.Join(t.TempDir(), "state"), home: home}
		legacy, _ := legacyAutostartPath("darwin", home)
		current, _ := autostartPath("darwin", home)
		if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(legacy, []byte("<!-- "+autostartMarker+" -->\n<plist/>"), 0600); err != nil {
			t.Fatal(err)
		}
		a.migrateLegacyAutostart()
		if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
			t.Fatalf("legacy plist not removed: %v", err)
		}
		if !autostartOwnedFile(current) {
			t.Fatalf("new plist not created at %s", current)
		}
	})

	t.Run("darwin absent legacy creates nothing", func(t *testing.T) {
		desktopGOOS = "darwin"
		home := t.TempDir()
		a := &App{home: home}
		a.migrateLegacyAutostart()
		current, _ := autostartPath("darwin", home)
		if _, err := os.Lstat(current); !os.IsNotExist(err) {
			t.Fatalf("created autostart when none existed: %v", err)
		}
	})

	t.Run("darwin foreign legacy untouched", func(t *testing.T) {
		desktopGOOS = "darwin"
		home := t.TempDir()
		a := &App{home: home}
		legacy, _ := legacyAutostartPath("darwin", home)
		current, _ := autostartPath("darwin", home)
		if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(legacy, []byte("user file"), 0600); err != nil {
			t.Fatal(err)
		}
		a.migrateLegacyAutostart()
		if _, err := os.Lstat(legacy); err != nil {
			t.Fatalf("foreign legacy file removed: %v", err)
		}
		if _, err := os.Lstat(current); !os.IsNotExist(err) {
			t.Fatalf("created new entry for foreign legacy file: %v", err)
		}
	})

	t.Run("linux owned legacy replaced and existing new deduplicates", func(t *testing.T) {
		desktopGOOS = "linux"
		home := t.TempDir()
		a := &App{home: home}
		legacy, _ := legacyAutostartPath("linux", home)
		current, _ := autostartPath("linux", home)
		if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(legacy, []byte("[Desktop Entry]\nComment="+autostartMarker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		a.migrateLegacyAutostart()
		if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
			t.Fatalf("legacy desktop entry not removed: %v", err)
		}
		if !autostartOwnedFile(current) {
			t.Fatalf("new desktop entry not created at %s", current)
		}
		if err := os.WriteFile(legacy, []byte("[Desktop Entry]\nComment="+autostartMarker+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		a.migrateLegacyAutostart()
		if _, err := os.Lstat(legacy); !os.IsNotExist(err) {
			t.Fatalf("duplicate legacy desktop entry not removed: %v", err)
		}
	})

	t.Run("linux AppImage helper validates mount and file", func(t *testing.T) {
		tmp := t.TempDir()
		appDir := filepath.Join(tmp, "mount")
		exe := filepath.Join(appDir, "usr", "bin", "MeDrop")
		appImage := filepath.Join(tmp, "MeDrop-linux-x64.AppImage")
		if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, []byte("bin"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(appImage, []byte("img"), 0755); err != nil {
			t.Fatal(err)
		}
		if got := appRestartExecutableFrom("linux", exe, appImage, appDir); got != appImage {
			t.Fatalf("got %q, want %q", got, appImage)
		}
		if got := appRestartExecutableFrom("darwin", exe, appImage, appDir); got != exe {
			t.Fatalf("non-linux used APPIMAGE: %q", got)
		}
		outside := filepath.Join(tmp, "other", "MeDrop")
		if got := appRestartExecutableFrom("linux", outside, appImage, appDir); got != outside {
			t.Fatalf("exe outside APPDIR used APPIMAGE: %q", got)
		}
		if got := appRestartExecutableFrom("linux", exe, "relative.AppImage", appDir); got != exe {
			t.Fatalf("relative APPIMAGE accepted: %q", got)
		}
		link := filepath.Join(tmp, "link.AppImage")
		if err := os.Symlink(appImage, link); err == nil {
			if got := appRestartExecutableFrom("linux", exe, link, appDir); got != exe {
				t.Fatalf("symlink APPIMAGE accepted: %q", got)
			}
		}
	})
}

func TestChoosePairingImage(t *testing.T) {
	a := &App{}
	ctx := t.Context()
	writePNG := func(name string, im image.Image) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		var b bytes.Buffer
		if err := png.Encode(&b, im); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fixture := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	fixture.SetNRGBA(0, 0, color.NRGBA{A: 255})
	// Transparent black should be composited over white.
	path := writePNG("card.png", fixture)
	choose := func(path string) func() (string, error) { return func() (string, error) { return path, nil } }
	if got, err := a.choosePairingImage(ctx, choose("")); got != nil || err != nil {
		t.Fatal("cancel did not return cleanly")
	}
	got, err := a.choosePairingImage(ctx, choose(path))
	if err != nil || got == nil || got.Width != 2 || got.Height != 1 {
		t.Fatalf("valid PNG failed: %v", err)
	}
	data, err := base64.StdEncoding.DecodeString(got.RGBA)
	if err != nil || !bytes.Equal(data, []byte{0, 0, 0, 255, 255, 255, 255, 255}) {
		t.Fatal("unexpected pixels")
	}
	bad := filepath.Join(t.TempDir(), "corrupt.png")
	if err := os.WriteFile(bad, make([]byte, 30), 0600); err != nil {
		t.Fatal(err)
	}
	oversize := writePNG("too-wide.png", image.NewRGBA(image.Rect(0, 0, 1025, 1)))
	for _, p := range []string{bad, oversize, "relative.png", filepath.Dir(path)} {
		if got, err := a.choosePairingImage(ctx, choose(p)); got != nil || err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	symlink := filepath.Join(t.TempDir(), "link.png")
	if os.Symlink(path, symlink) == nil {
		if got, err := a.choosePairingImage(ctx, choose(symlink)); got != nil || err == nil {
			t.Fatal("symlink accepted")
		}
	}
	if got, err := a.choosePairingImage(ctx, func() (string, error) {
		if inner, err := a.choosePairingImage(ctx, choose(path)); inner != nil || err == nil {
			t.Fatal("concurrent dialog accepted")
		}
		return "", nil
	}); got != nil || err != nil {
		t.Fatal("outer cancel failed")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := a.choosePairingImage(cancelled, func() (string, error) { t.Fatal("cancelled context opened dialog"); return "", nil }); got != nil || err == nil {
		t.Fatal("cancelled request accepted")
	}
}

func TestDismissInboxRecordExactReviewAndReceipt(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-0"
	digest := strings.Repeat("d", 64)
	item := desktopDismissItem{Key: key, Digest: digest, Name: "fixture", Path: "inbox/fixture", Size: 42, Sender: "lab", Kind: "file"}
	var mu sync.Mutex
	posts := 0
	reply := `{"dismissed":true}`
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/inbox":
			_ = json.NewEncoder(w).Encode([]desktopDismissItem{item})
		case "POST /v1/inbox/dismiss":
			posts++
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["transfer_key"] != key || body["expected_digest"] != digest {
				t.Error("dismiss was not exact")
			}
			w.WriteHeader(status)
			w.Write([]byte(reply))
		default:
			t.Error("unexpected route")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	count := func() int { mu.Lock(); defer mu.Unlock(); return posts }
	yes := func(n desktopDismissItem) (bool, error) { return n.Key == key && n.Digest == digest, nil }
	if ok, err := a.dismissInboxRecord(t.Context(), "bad", digest, yes); err == nil || ok || count() != 0 {
		t.Fatal("invalid key accepted")
	}
	if ok, err := a.dismissInboxRecord(t.Context(), key, digest, func(desktopDismissItem) (bool, error) { return false, nil }); err != nil || ok || count() != 0 {
		t.Fatal("cancelled dialog dismissed record")
	}
	if ok, err := a.dismissInboxRecord(t.Context(), key, digest, func(desktopDismissItem) (bool, error) {
		mu.Lock()
		item.Path = "inbox/changed"
		mu.Unlock()
		return true, nil
	}); err == nil || ok || count() != 0 {
		t.Fatal("changed record dismissed")
	}
	if ok, err := a.dismissInboxRecord(t.Context(), key, digest, yes); err != nil || !ok || count() != 1 {
		t.Fatal("verified dismissal failed", err)
	}
	mu.Lock()
	status = http.StatusAccepted
	mu.Unlock()
	if ok, err := a.dismissInboxRecord(t.Context(), key, digest, yes); err == nil || ok {
		t.Fatal("wrong HTTP status accepted")
	}
	mu.Lock()
	status = http.StatusOK
	mu.Unlock()
	for _, bad := range []string{`{}`, `{"dismissed":false}`, `{"dismissed":false,"dismissed":true}`, `{"dismissed":true,"path":"extra"}`} {
		mu.Lock()
		reply = bad
		mu.Unlock()
		if ok, err := a.dismissInboxRecord(t.Context(), key, digest, yes); err == nil || ok {
			t.Fatal("invalid receipt accepted")
		}
	}
}

func TestStartupShareSelectionIsLocalBoundedDraft(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file with spaces.txt")
	folder := filepath.Join(root, "folder")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if paths, err := parseShareSelection(false, nil); err != nil || len(paths) != 0 {
		t.Fatal("normal launch failed")
	}
	if _, err := parseShareSelection(false, []string{file}); err == nil {
		t.Fatal("unflagged selection accepted")
	}
	paths, err := parseShareSelection(true, []string{file, folder, file})
	if err != nil || len(paths) != 2 || paths[0] != file || paths[1] != folder {
		t.Fatalf("selection failed: %v", err)
	}
	a := &App{quick: true, startupPaths: paths}
	first := a.InitialShareSelection()
	first[0] = "replacement"
	if !a.QuickShare() || a.InitialShareSelection()[0] != file {
		t.Fatal("selection draft was mutable")
	}
	for _, args := range [][]string{
		nil, {"relative.txt"}, {"https://example.org/file"}, {"//remote/host/file"}, {`\\remote\host\file`},
		{filepath.Join(root, "missing")}, {file, filepath.Join(root, "missing")}, {file + "\n"},
		{strings.Repeat("x", 4097)}, {filepath.VolumeName(root) + string(filepath.Separator)},
	} {
		if files, err := parseShareSelection(true, args); err == nil || len(files) != 0 {
			t.Fatal("invalid selection accepted")
		}
	}
	many := make([]string, 257)
	for i := range many {
		many[i] = file
	}
	if _, err := parseShareSelection(true, many); err == nil {
		t.Fatal("oversized selection accepted")
	}
	link := filepath.Join(root, "link")
	if os.Symlink(file, link) == nil {
		if _, err := parseShareSelection(true, []string{link}); err == nil {
			t.Fatal("symlink selection accepted")
		}
	}
}

func TestNativeQRLeaseRequiresExactConfirmedSingleUse(t *testing.T) {
	a := &App{}
	token, err := a.reserveNativeQR(t.Context())
	if err != nil || len(token) != 32 {
		t.Fatal("reserve failed")
	}
	if _, err := a.reserveNativeQR(t.Context()); err == nil {
		t.Fatal("duplicate reservation")
	}
	confirm := func() (bool, error) { return true, nil }
	raw := "deviceshare://pair?v=1&name=synthetic"
	scan := func(context.Context) (string, error) { return raw, nil }
	if _, err := a.runNativeQR("wrong", func() (bool, error) { t.Fatal("wrong reservation asked permission"); return false, nil }, scan); err == nil {
		t.Fatal("wrong reservation accepted")
	}
	a.cancelNativeQR("wrong")
	value, err := a.runNativeQR(token, confirm, scan)
	if err != nil || value != raw {
		t.Fatal("confirmed scan failed")
	}
	if _, err := a.runNativeQR(token, confirm, scan); err == nil {
		t.Fatal("reservation replayed")
	}
	token, err = a.reserveNativeQR(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if value, err := a.runNativeQR(token, func() (bool, error) { return false, nil }, func(context.Context) (string, error) { t.Fatal("declined camera started"); return "", nil }); err != nil || value != "" {
		t.Fatal("decline failed")
	}
	token, err = a.reserveNativeQR(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a.cancelNativeQR(token)
	if _, err := a.runNativeQR(token, confirm, scan); err == nil {
		t.Fatal("cancelled reservation ran")
	}
	for _, raw := range []string{"http://example.org", "deviceshare://pair?bad\n", "deviceshare://pair?" + strings.Repeat("a", 1024), "deviceshare://pair?\xff"} {
		token, err = a.reserveNativeQR(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if value, err := a.runNativeQR(token, confirm, func(context.Context) (string, error) { return raw, nil }); err == nil || value != "" {
			t.Fatal("malformed QR returned")
		}
	}
}

func TestNativeQRCancelDuringConfirmationAndScan(t *testing.T) {
	a := &App{}
	token, err := a.reserveNativeQR(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if value, err := a.runNativeQR(token, func() (bool, error) { a.cancelNativeQR(token); return true, nil }, func(context.Context) (string, error) { t.Fatal("camera ran after cancel"); return "", nil }); err == nil || value != "" {
		t.Fatal("cancellation not recognized")
	}
	token, err = a.reserveNativeQR(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := a.runNativeQR(token, func() (bool, error) { return true, nil }, func(ctx context.Context) (string, error) {
			close(started)
			<-ctx.Done()
			return "deviceshare://pair?late", nil
		})
		done <- err
	}()
	<-started
	if _, err := a.reserveNativeQR(t.Context()); err == nil {
		t.Fatal("overlapping camera accepted")
	}
	a.stopNativeQR()
	if err := <-done; err == nil {
		t.Fatal("late cancelled result accepted")
	}
	next, err := a.reserveNativeQR(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	a.cancelNativeQR(token)
	if _, err := a.runNativeQR(next, func() (bool, error) { return false, nil }, nil); err != nil {
		t.Fatal("stale cancellation affected new reservation")
	}
}

func TestForwardInboxExactPinnedReviewAndReceipt(t *testing.T) {
	key := strings.Repeat("a", 64) + "-" + strings.Repeat("b", 64) + "-1"
	digest := strings.Repeat("d", 64)
	pin := strings.Repeat("c", 64)
	transferID := strings.Repeat("f", 64)
	item := desktopDismissItem{Key: key, Digest: digest, Name: "fixture", Path: "inbox/fixture", Size: 42, Sender: "lab", Kind: "file"}
	var mu sync.Mutex
	currentPin := pin
	posts := 0
	status := http.StatusAccepted
	inboxStatus, peersStatus := http.StatusOK, http.StatusOK
	reply := `{"transfer_id":"` + transferID + `"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/inbox":
			w.WriteHeader(inboxStatus)
			_ = json.NewEncoder(w).Encode([]desktopDismissItem{item})
		case "GET /v1/peers":
			w.WriteHeader(peersStatus)
			_ = json.NewEncoder(w).Encode([]map[string]string{{"name": "destination", "fingerprint": currentPin}})
		case "POST /v1/inbox/forward":
			posts++
			var body map[string]string
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 4 || body["transfer_key"] != key || body["expected_digest"] != digest || body["peer"] != "destination" || body["target_fingerprint"] != pin {
				t.Error("forward was not exact or pinned")
			}
			w.WriteHeader(status)
			w.Write([]byte(reply))
		default:
			t.Error("unexpected route")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	count := func() int { mu.Lock(); defer mu.Unlock(); return posts }
	yes := func(n desktopDismissItem) (bool, error) { return n.Key == key && n.Digest == digest, nil }
	if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, func(desktopDismissItem) (bool, error) { return false, nil }); err != nil || id != "" || count() != 0 {
		t.Fatal("cancelled dialog forwarded item")
	}
	if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, func(desktopDismissItem) (bool, error) {
		mu.Lock()
		currentPin = strings.Repeat("e", 64)
		mu.Unlock()
		return true, nil
	}); err == nil || id != "" || count() != 0 {
		t.Fatal("changed recipient forwarded")
	}
	mu.Lock()
	currentPin = pin
	item.Path = "/external/fixture"
	mu.Unlock()
	if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, func(desktopDismissItem) (bool, error) {
		t.Fatal("external file reviewed as managed")
		return false, nil
	}); err == nil || id != "" || count() != 0 {
		t.Fatal("external path forwarded")
	}
	mu.Lock()
	item.Path = "inbox/fixture"
	mu.Unlock()
	for _, wrong := range []string{"inbox", "peers"} {
		mu.Lock()
		if wrong == "inbox" {
			inboxStatus = http.StatusAccepted
		} else {
			peersStatus = http.StatusAccepted
		}
		mu.Unlock()
		if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, func(desktopDismissItem) (bool, error) {
			t.Fatal("wrong status reached native review")
			return false, nil
		}); err == nil || id != "" || count() != 0 {
			t.Fatal("wrong GET status accepted")
		}
		mu.Lock()
		inboxStatus, peersStatus = http.StatusOK, http.StatusOK
		mu.Unlock()
	}
	if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, yes); err != nil || id != transferID || count() != 1 {
		t.Fatal("verified forward failed", err)
	}
	mu.Lock()
	status = http.StatusOK
	mu.Unlock()
	if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, yes); err == nil || id != "" {
		t.Fatal("non-202 receipt accepted")
	}
	mu.Lock()
	status = http.StatusAccepted
	reply = `{"transfer_id":"` + transferID + `","extra":true}`
	mu.Unlock()
	if id, err := a.forwardInboxRecord(t.Context(), key, digest, "destination", pin, yes); err == nil || id != "" {
		t.Fatal("extra receipt fields accepted")
	}
	for _, n := range []desktopDismissItem{
		{Path: "inbox/../x", Kind: "file", Size: 1}, {Path: "inbox/ok", Kind: "file", Size: 512<<20 + 1},
		{Path: "inbox/ok", Kind: "text", Size: 1<<20 + 1}, {Path: "inbox/ok", Kind: "unknown", Size: 0},
	} {
		if forwardManagedItem(n) {
			t.Fatal("unsupported forward source accepted")
		}
	}
}

func TestPrivateListenerReviewRequiresExactAssignedAddress(t *testing.T) {
	a := &App{state: t.TempDir(), daemon: filepath.Join(t.TempDir(), "shared")}
	choices := []PrivateInterface{{Name: "test", Address: "100.64.20.3", VPN: true}, {Name: "test", Address: "10.0.0.2"}, {Name: "test6", Address: "fd00::2"}}
	inventory := func() ([]PrivateInterface, error) { return choices, nil }
	confirms, launches := 0, 0
	confirm := func(bind string) (bool, error) { confirms++; return false, nil }
	launch := func(bind string, exact bool) error {
		launches++
		if !exact || bind != "100.64.20.3:49821" {
			t.Fatalf("unexpected private bind: %q", bind)
		}
		return nil
	}
	for _, address := range []string{"0.0.0.0:49821", "127.0.0.1:49821", "8.8.8.8:49821", "10.0.0.99:49821", "100.64.20.3:0", "host:49821", "[::]:49821", "[fe80::2%eth0]:49821"} {
		if _, err := a.reviewStartPrivateDaemon(address, confirm, inventory, launch); err == nil {
			t.Fatalf("unsafe address accepted: %q", address)
		}
	}
	if confirms != 0 || launches != 0 {
		t.Fatal("invalid address triggered an action")
	}
	if started, err := a.reviewStartPrivateDaemon("100.64.20.3:49821", confirm, inventory, launch); err != nil || started || confirms != 1 || launches != 0 {
		t.Fatal("cancelled review launched")
	}
	drop := func(bind string) (bool, error) { choices = nil; return true, nil }
	if _, err := a.reviewStartPrivateDaemon("100.64.20.3:49821", drop, inventory, launch); err == nil || launches != 0 {
		t.Fatal("stale interface launched")
	}
	choices = []PrivateInterface{{Address: "100.64.20.3", VPN: true}}
	accept := func(bind string) (bool, error) { return bind == "100.64.20.3:49821", nil }
	if started, err := a.reviewStartPrivateDaemon("100.64.20.3:49821", accept, inventory, launch); err != nil || !started || launches != 1 {
		t.Fatalf("approved exact launch: %v, %v", started, err)
	}
}
func TestTailscaleInventoryReadOnly(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/discovery/tailscale" || r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Write([]byte(`{"available":true,"candidates":[{"name":"lab","address":"100.64.0.3:49821","alternate_addresses":["[fd00::1]:49821"]}],"message":"address hint"}`))
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	result, err := a.TailscaleCandidates()
	if err != nil || !result.Available || len(result.Candidates) != 1 || result.Candidates[0].Address != "100.64.0.3:49821" || calls != 1 {
		t.Fatalf("inventory: %+v %v calls=%d", result, err, calls)
	}
}

func TestBundledDaemonPathRequiresCompletePackage(t *testing.T) {
	for _, platform := range []string{"linux", "darwin", "windows"} {
		t.Run(platform, func(t *testing.T) {
			root := t.TempDir()
			self, suffix := filepath.Join(root, "device-share-desktop"), ""
			if platform == "darwin" {
				self = filepath.Join(root, "MeDrop.app", "Contents", "MacOS", "device-share-desktop")
			}
			if platform == "windows" {
				suffix = ".exe"
				self += suffix
			}
			if err := os.MkdirAll(filepath.Dir(self), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(self, []byte("fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(root, "bin"), 0700); err != nil {
				t.Fatal(err)
			}
			candidate := filepath.Join(root, "bin", "shared"+suffix)
			if err := os.WriteFile(candidate, []byte("fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			if got := bundledDaemonPath(self, platform); got != "" {
				t.Fatalf("incomplete package proposed daemon: %s", got)
			}
			for _, name := range []string{"DESKTOP-README.md", "SECURITY.md"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte("fixture"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			exact, err := filepath.EvalSymlinks(candidate)
			if err != nil {
				t.Fatal(err)
			}
			if got := bundledDaemonPath(self, platform); got != exact {
				t.Fatalf("package path %q != %q", got, exact)
			}
			if platform == "darwin" {
				helpers := filepath.Join(root, "MeDrop.app", "Contents", "Helpers")
				if err := os.Mkdir(helpers, 0700); err != nil {
					t.Fatal(err)
				}
				helperDaemon := filepath.Join(helpers, "shared")
				outside := filepath.Join(t.TempDir(), "outside-shared")
				if err := os.WriteFile(outside, []byte("fixture"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, helperDaemon); err == nil {
					if got := bundledDaemonPath(self, platform); got != exact {
						t.Fatalf("symlink helper accepted: got %q, want fallback %q", got, exact)
					}
					if err := os.Remove(helperDaemon); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(helperDaemon, []byte("fixture"), 0700); err != nil {
					t.Fatal(err)
				}
				exactHelper, err := filepath.EvalSymlinks(helperDaemon)
				if err != nil {
					t.Fatal(err)
				}
				if got := bundledDaemonPath(self, platform); got != exactHelper {
					t.Fatalf("helpers path %q != %q", got, exactHelper)
				}
				standalone := filepath.Join(t.TempDir(), "MeDrop.app")
				standSelf := filepath.Join(standalone, "Contents", "MacOS", "MeDrop")
				standHelper := filepath.Join(standalone, "Contents", "Helpers", "shared")
				if err := os.MkdirAll(filepath.Dir(standSelf), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(standHelper), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(standSelf, []byte("fixture"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(standHelper, []byte("fixture"), 0700); err != nil {
					t.Fatal(err)
				}
				wantStand, err := filepath.EvalSymlinks(standHelper)
				if err != nil {
					t.Fatal(err)
				}
				if got := bundledDaemonPath(standSelf, platform); got != wantStand {
					t.Fatalf("standalone app bundle path %q != %q", got, wantStand)
				}
			}
		})
	}
}

func TestDeviceSuggestionsAndExactSharingGrant(t *testing.T) {
	pin := strings.Repeat("d", 64)
	writes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer desktop-fixture-token" {
			t.Error("missing local authorization")
		}
		switch r.URL.Path {
		case "/v1/discovery":
			if r.Method != http.MethodGet {
				t.Error("unexpected write")
			}
			fmt.Fprint(w, `{"enabled":true,"candidates":[{"name":"Nearby","address":"192.168.1.8:49821"}]}`)
		case "/v1/discovery/tailscale-grants":
			if r.Method == http.MethodGet {
				fmt.Fprint(w, `{"peers":[]}`)
				return
			}
			var grant TailscaleGrant
			if json.NewDecoder(r.Body).Decode(&grant) != nil || grant.Peer != "paired" || grant.Fingerprint != pin || !grant.Enabled {
				t.Errorf("invalid grant: %+v", grant)
			}
			writes++
			json.NewEncoder(w).Encode(grant)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	a := daemonFixture(t, strings.TrimPrefix(srv.URL, "http://"))
	nearby, err := a.NearbyCandidates()
	if err != nil || !nearby.Available || len(nearby.Candidates) != 1 || nearby.Candidates[0].Address != "192.168.1.8:49821" {
		t.Fatalf("nearby %+v %v", nearby, err)
	}
	if _, err := a.TailscaleGrants(); err != nil || writes != 0 {
		t.Fatalf("grant read: %v", err)
	}
	if _, err := a.SetTailscaleGrant("paired", "bad", true); err == nil || writes != 0 {
		t.Fatal("invalid pin was not rejected")
	}
	grant, err := a.SetTailscaleGrant("paired", pin, true)
	if err != nil || !grant.Enabled || writes != 1 || grant.Fingerprint != pin {
		t.Fatalf("grant %+v %v", grant, err)
	}
}
