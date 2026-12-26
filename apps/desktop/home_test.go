package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTurningOnSavesToDownloadsOnce(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	downloads := filepath.Join(home, "Downloads")
	if err := os.Mkdir(downloads, 0700); err != nil {
		t.Fatal(err)
	}
	dir := ""
	var calls []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.Method == http.MethodPost {
			calls = append(calls, r.URL.Path)
		}
		switch r.URL.Path {
		case "/v1/config":
			if r.Method == http.MethodPost {
				var q map[string]string
				if json.Unmarshal(body["receiving"], &q) != nil || q["conflict_policy"] != "rename" {
					t.Errorf("unexpected config %s", body["receiving"])
				}
				dir = q["default_dir"]
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"receiving": map[string]any{"conflict_policy": "reject", "default_dir": dir, "preserve_times": false, "preserve_permissions": false}, "per_peer": map[string]any{}})
		case "/v1/listening":
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	a.home = home
	for range 2 {
		if err := a.SetReceiving(true); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(calls, " "); dir != downloads || got != "/v1/config /v1/listening /v1/listening" {
		t.Fatalf("folder %q after %s", dir, got)
	}
}

func TestShowReceivedOnlyRevealsListedFiles(t *testing.T) {
	dir := t.TempDir()
	file, link, other := filepath.Join(dir, "a.txt"), filepath.Join(dir, "link"), filepath.Join(dir, "other")
	for _, p := range []string{file, other} {
		if err := os.WriteFile(p, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(other, link)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{{"path": file}, {"path": link}, {"path": filepath.Join(dir, "gone")}})
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	old, goos := revealRunner, desktopGOOS
	defer func() { revealRunner, desktopGOOS = old, goos }()
	desktopGOOS = "darwin"
	var shown []string
	revealRunner = func(p commandPlan) error { shown = append(shown, p.Args[1]); return nil }
	if err := a.ShowReceived(file); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{link, other, filepath.Join(dir, "gone"), "/etc/passwd"} {
		if a.ShowReceived(bad) == nil {
			t.Errorf("revealed %s", bad)
		}
	}
	if len(shown) != 1 || shown[0] != file {
		t.Fatalf("shown %v", shown)
	}
}

// The page starts the engine itself when it finds it gone. That may be sooner
// than RestartEngine looks, and is no failure.
func TestRestartAcceptsAnEngineStartedMeanwhile(t *testing.T) {
	var a *App
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/stop" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		if err := os.WriteFile(filepath.Join(a.state, "control.token"), []byte("the-new-engine"), 0600); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()
	a = daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	a.daemon = "/not/started/again"
	if err := a.RestartEngine(); err != nil {
		t.Fatal(err)
	}
}
