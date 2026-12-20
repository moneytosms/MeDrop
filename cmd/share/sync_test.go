package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteSyncContracts(t *testing.T) {
	state, source := t.TempDir(), t.TempDir()
	seen := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen++
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("expected authenticated post")
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["peer"] != "workstation" {
			t.Error("wrong peer")
		}
		switch r.URL.Path {
		case "/v1/sync":
			if body["grant"] != "docs" || body["source"] != source || body["dry_run"] != true {
				t.Errorf("wrong sync request: %v", body)
			}
		case "/v1/sync/grants":
			if body["name"] != "docs" || body["root"] != source {
				t.Errorf("wrong grant request: %v", body)
			}
		default:
			t.Errorf("wrong route %s", r.URL.Path)
		}
		w.Write([]byte("{}"))
	}))
	defer s.Close()
	for p, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, p), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][]string{{"sync", "--peer", "workstation", "--grant", "docs", "--dry-run", source}, {"sync-grants", "add", "docs", "workstation", source}} {
		if err := run(context.Background(), append([]string{"--state", state}, a...)); err != nil {
			t.Fatal(err)
		}
	}
	if seen != 2 {
		t.Fatalf("wrong request count: %d", seen)
	}
}

func TestWatchContract(t *testing.T) {
	state, source := t.TempDir(), t.TempDir()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sync/watches" || r.Header.Get("Authorization") != "Bearer watch-token" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Method == "GET" {
			w.Write([]byte("[]"))
			return
		}
		if r.Method != "POST" {
			t.Errorf("bad method %s", r.Method)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		switch body["action"] {
		case "add":
			if body["peer"] != "peer" || body["grant"] != "docs" || body["source"] != source || body["interval_seconds"] != float64(120) {
				t.Errorf("bad add: %v", body)
			}
		case "pause", "resume", "remove":
			if body["id"] != "watch-id" {
				t.Errorf("bad job: %v", body)
			}
		default:
			t.Errorf("unknown command: %v", body)
		}
		w.Write([]byte("{}"))
	}))
	defer s.Close()
	for p, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "watch-token"} {
		if err := os.WriteFile(filepath.Join(state, p), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, a := range [][]string{{"list"}, {"add", "peer", "docs", source, "120"}, {"pause", "watch-id"}, {"resume", "watch-id"}, {"remove", "watch-id"}} {
		if err := run(context.Background(), append([]string{"--state", state, "watch"}, a...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(context.Background(), []string{"--state", state, "watch", "add", "peer", "docs", source, "0"}); err == nil {
		t.Fatal("accepted invalid interval")
	}
}
