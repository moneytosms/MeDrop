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
	"sync/atomic"
	"testing"
	"time"
)

func TestClipboardHistoryCLI(t *testing.T) {
	const id = "ABCDEFGHIJKLMNOPQRSTUVWX"
	const route = "/v1/clipboard/history"
	var enabled atomic.Bool
	requests := make(chan string, 16)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
		if r.Header.Get("Authorization") != "Bearer history-local-token" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET " + route:
			if !enabled.Load() {
				_, _ = io.WriteString(w, ` {"enabled":false,"entries":[]} `)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "entries": []map[string]any{{"id": id, "format": "text", "received": time.Unix(1, 0), "size": 193, "peer": "Desk\x1b[31m\u202e", "preview": "\x1b[2m" + strings.Repeat("x", 185) + "fixture-suffix", "future": true}}})
		case "DELETE " + route:
			_, _ = io.WriteString(w, `{"deleted":3}`)
		case "DELETE " + route + "/" + id:
			_, _ = io.WriteString(w, `{"deleted":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "history-local-token"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	take := func(want string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("got request %q, want %q", got, want)
			}
		default:
			t.Fatalf("missing request %q", want)
		}
	}
	call := func(machine bool, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := runClipboardHistory(t.Context(), state, machine, args, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if v := call(false, "list"); !strings.Contains(v, "history is disabled") {
		t.Fatal("missing disabled state")
	}
	take("GET " + route)
	if v := call(true); v != "{\"enabled\":false,\"entries\":[]}\n" {
		t.Fatalf("bad JSON %q", v)
	}
	take("GET " + route)
	enabled.Store(true)
	if v := call(false, "list"); !strings.Contains(v, id) || strings.ContainsAny(v, "\x1b\u202e") || strings.Contains(v, "fixture-suffix") {
		t.Fatal("unbounded or unsafe output")
	}
	take("GET " + route)
	if v := call(true, "list"); !json.Valid([]byte(v)) || !strings.Contains(v, `"future":true`) {
		t.Fatal("machine output dropped fields")
	}
	take("GET " + route)
	for _, args := range [][]string{{"history", "list"}, {"clip", "history", "list"}} {
		if err := run(t.Context(), append([]string{"--state", state}, args...)); err != nil {
			t.Fatal(err)
		}
		take("GET " + route)
	}
	if v := call(true, "delete", id); v != "{\"deleted\":1}\n" {
		t.Fatal("bad delete receipt")
	}
	take("DELETE " + route + "/" + id)
	if v := call(false, "clear"); !strings.Contains(v, "Deleted 3") {
		t.Fatal("bad clear receipt")
	}
	take("DELETE " + route)
	for _, args := range [][]string{{"delete", "../config"}, {"delete"}, {"clear", "extra"}} {
		if err := runClipboardHistory(t.Context(), state, false, args, io.Discard); err == nil {
			t.Fatal("invalid args accepted")
		}
	}
	select {
	case req := <-requests:
		t.Fatalf("invalid args called daemon: %s", req)
	default:
	}
}
