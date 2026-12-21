package bindings

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type controlRecord struct {
	Method string
	Path   string
	Auth   string
	Body   string
}

func fakeControl(t *testing.T) (*Session, func() []controlRecord) {
	t.Helper()
	dir := t.TempDir()
	var mu sync.Mutex
	var seen []controlRecord
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		mu.Lock()
		seen = append(seen, controlRecord{Method: r.Method, Path: r.URL.Path,
			Auth: r.Header.Get("Authorization"), Body: string(body)})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/config" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"receiving":{"conflict_policy":"reject","default_dir":"","preserve_times":false,"preserve_permissions":false},"per_peer":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(server.Close)
	host, port, err := net.SplitHostPort(strings.TrimPrefix(server.URL, "http://"))
	if err != nil || host != "127.0.0.1" {
		t.Fatalf("unexpected test server address %q: %v", server.URL, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.addr"), []byte(host+":"+port+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control.token"), []byte("test-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &Session{state: dir}, func() []controlRecord {
		mu.Lock()
		defer mu.Unlock()
		return append([]controlRecord(nil), seen...)
	}
}

func TestConfigControlRoutes(t *testing.T) {
	session, records := fakeControl(t)
	raw, err := session.GetConfig()
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Receiving struct {
			ConflictPolicy string `json:"conflict_policy"`
			DefaultDir     string `json:"default_dir"`
		} `json:"receiving"`
		PerPeer map[string]any `json:"per_peer"`
	}
	if err := json.Unmarshal([]byte(raw), &config); err != nil || config.Receiving.ConflictPolicy != "reject" || config.PerPeer == nil {
		t.Fatalf("unexpected config %q (%v)", raw, err)
	}
	update := `{"receiving":{"conflict_policy":"rename","default_dir":"","preserve_times":true},"per_peer":{"Office":{"receiving_dir":""}}}`
	if _, err := session.UpdateConfig(update); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Call("GET", "config", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Call("POST", "config", `{"receiving":{"conflict_policy":"overwrite"}}`); err != nil {
		t.Fatal(err)
	}
	seen := records()
	if len(seen) != 4 {
		t.Fatalf("unexpected control calls: %+v", seen)
	}
	if seen[0].Method != http.MethodGet || seen[0].Path != "/v1/config" || seen[0].Auth != "Bearer test-token" {
		t.Fatalf("unexpected GET config request: %+v", seen[0])
	}
	if seen[1].Method != http.MethodPost || seen[1].Path != "/v1/config" || seen[1].Body != update {
		t.Fatalf("unexpected POST config request: %+v", seen[1])
	}
	if seen[2].Method != http.MethodGet || seen[3].Method != http.MethodPost {
		t.Fatalf("Call whitelist did not route config: %+v", seen)
	}
}

func TestConfigUpdateAcceptsAbsoluteFolders(t *testing.T) {
	session, records := fakeControl(t)
	folder := filepath.Join(t.TempDir(), "incoming # % with spaces")
	payload, err := json.Marshal(map[string]any{
		"receiving": map[string]string{"default_dir": folder},
		"per_peer": map[string]map[string]string{
			"Office": {"receiving_dir": filepath.Join(folder, "office")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.UpdateConfig(string(payload)); err != nil {
		t.Fatal(err)
	}
	seen := records()
	if len(seen) != 1 || seen[0].Body != string(payload) {
		t.Fatalf("absolute folder update was not forwarded unchanged: %+v", seen)
	}
}

func TestConfigUpdateValidation(t *testing.T) {
	session, records := fakeControl(t)
	bad := []string{
		"",
		"{}",
		`[]`,
		`{"receiving":{"conflict_policy":"delete"}}`,
		`{"receiving":{"default_dir":"/tmp/\u0000bad"}}`,
		`{"receiving":{"default_dir":"` + strings.Repeat("a", 4097) + `"}}`,
		`{"receiving":{"unknown":true}}`,
		`{"per_peer":{"Office":{}}}`,
		`{"per_peer":{"":{ "receiving_dir":""}}}`,
		`{"receiving":{"default_dir":"relative/path"}}`,
		`{"per_peer":{"Office":{"receiving_dir":"relative"}}}`,
		`{"per_peer":{"Office":{"receiving_dir":"ok"}}} trailing`,
		`{"receiving":{"conflict_policy":"reject"}} {"receiving":{}}`,
	}
	for _, payload := range bad {
		if _, err := session.UpdateConfig(payload); err == nil {
			t.Fatalf("accepted invalid config update %q", payload)
		}
		if _, err := session.Call("POST", "config", payload); err == nil {
			t.Fatalf("Call bypassed config validation for %q", payload)
		}
	}
	if seen := records(); len(seen) != 0 {
		t.Fatalf("invalid config updates reached the daemon: %+v", seen)
	}
	if _, err := session.Call("POST", "clipboard/offer", `{}`); err == nil {
		t.Fatal("untyped clipboard route was exposed")
	}
	if _, err := session.Call("GET", "unknown", ""); err == nil {
		t.Fatal("unsupported route was exposed")
	}
}
