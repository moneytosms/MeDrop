package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDaemonListenRequiresExplicitPrivateOrLoopback(t *testing.T) {
	for _, s := range []string{"127.0.0.1:0", "[::1]:0", "192.168.1.2:0", "100.64.0.1:8", "[fd00::1]:0"} {
		if _, err := daemonListen(s); err != nil {
			t.Errorf("rejected %s", s)
		}
	}
	for _, s := range []string{"0.0.0.0:0", "[::]:0", "8.8.8.8:0", "localhost:0", "127.0.0.1:65536", "[fe80::1%eth0]:0"} {
		if _, err := daemonListen(s); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
func TestDaemonStatusAndStopUseAuthenticatedLoopback(t *testing.T) {
	calls := make(chan string, 2)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		calls <- r.Method + " " + r.URL.Path
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if err := runDaemon(t.Context(), state, true, []string{"status"}, &b); err != nil {
		t.Fatal(err)
	}
	var status struct {
		Reachable bool `json:"reachable"`
	}
	if json.Unmarshal(b.Bytes(), &status) != nil || !status.Reachable {
		t.Fatal("status missing reachable")
	}
	if err := runDaemon(t.Context(), state, true, []string{"stop"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || <-calls != "GET /v1/status" || <-calls != "POST /v1/stop" {
		t.Fatal("unexpected daemon routes")
	}
}
