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

func TestClipAutoRequiresExactExplicitTarget(t *testing.T) {
	pin := strings.Repeat("a", 64)
	requests := make(chan map[string]string, 8)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/clipboard/auto" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("wrong control request")
		}
		var p map[string]string
		if json.NewDecoder(r.Body).Decode(&p) != nil {
			t.Error("invalid request")
		}
		requests <- p
		_, _ = io.WriteString(w, `{"runtime":"not_implemented","paused":true,"target_eligible":false}`)
	}))
	defer s.Close()
	state := t.TempDir()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][]string{{"select", "Desk"}, {"select", "Desk", strings.Repeat("x", 64)}, {"resume", "Desk"}, {"push"}} {
		if err := runClipAuto(t.Context(), state, false, a, io.Discard); err == nil {
			t.Fatalf("accepted %v", a)
		}
	}
	if len(requests) != 0 {
		t.Fatal("invalid selection contacted daemon")
	}
	for _, a := range [][]string{{"status"}, {"select", "Desk", strings.ToUpper(pin)}, {"pause"}, {"resume"}, {"clear"}} {
		var buf bytes.Buffer
		if err := runClipAuto(t.Context(), state, true, a, &buf); err != nil || !json.Valid(buf.Bytes()) || !strings.Contains(buf.String(), "not_implemented") {
			t.Fatalf("%v: unexpected status %q %v", a, buf.String(), err)
		}
		q := <-requests
		if q["action"] != a[0] {
			t.Fatal("wrong action")
		}
		if a[0] == "select" && (q["peer"] != "Desk" || q["fingerprint"] != pin) {
			t.Fatal("wrong target")
		}
	}
}
