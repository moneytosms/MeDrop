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
	requests := make(chan map[string]any, 4)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		requests <- body
		w.Write([]byte("{}"))
	}))
	defer s.Close()
	for p, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, p), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	opts := []struct {
		args []string
		want []string
	}{
		{[]string{"sync", "--peer", "workstation", "--grant", "docs", "--dry-run", source}, nil},
		{[]string{"sync-grants", "add", "docs", "workstation", source}, nil},
		{[]string{"sync", "--peer", "workstation", "--grant", "docs", "--dry-run", "--gitignore", "--delete", "--preserve-times", "--preserve-permissions", source}, []string{"gitignore", "delete", "preserve_times", "preserve_mode"}},
		{[]string{"sync-grants", "add", "--allow-delete", "--allow-metadata", "docs", "workstation", source}, []string{"allow_delete", "allow_metadata"}},
	}
	for _, opt := range opts {
		if err := run(context.Background(), append([]string{"--state", state}, opt.args...)); err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		select {
		case body = <-requests:
		default:
			t.Fatal("no daemon request")
		}
		want := map[string]bool{}
		for _, key := range opt.want {
			want[key] = true
		}
		for _, key := range []string{"gitignore", "delete", "preserve_times", "preserve_mode", "allow_delete", "allow_metadata"} {
			if value, set := body[key]; set != want[key] || (set && value != true) {
				t.Errorf("%v: unexpected %s in %v", opt.args, key, body)
			}
		}
	}
	for _, args := range [][]string{
		{"sync", "--delete", source, source},
		{"scp", "--delete", source, "host:out"},
		{"rsync", "--preserve-times", source, "host:out"},
		{"sync", "--peer", "workstation", "--grant", "docs", "--include-hidden", source},
		{"sync-grants", "add", "--allow-delete", "docs", "workstation"},
	} {
		if err := run(context.Background(), append([]string{"--state", state}, args...)); err == nil {
			t.Errorf("accepted invalid arguments %v", args)
		}
	}
	select {
	case body := <-requests:
		t.Errorf("invalid arguments reached daemon: %v", body)
	default:
	}
}

func TestWatchContract(t *testing.T) {
	state, source := t.TempDir(), t.TempDir()
	requests := make(chan map[string]any, 8)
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
		requests <- body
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
	for _, a := range [][]string{{"list"}, {"add", "peer", "docs", source, "120"}, {"add", "--gitignore", "--delete", "--preserve-times", "--preserve-permissions", "peer", "docs", source, "120"}, {"pause", "watch-id"}, {"resume", "watch-id"}, {"remove", "watch-id"}} {
		if err := run(context.Background(), append([]string{"--state", state, "watch"}, a...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(context.Background(), []string{"--state", state, "watch", "add", "peer", "docs", source, "0"}); err == nil {
		t.Fatal("accepted invalid interval")
	}
	legacy, explicit := <-requests, <-requests
	for _, key := range []string{"gitignore", "delete", "preserve_times", "preserve_mode"} {
		if _, found := legacy[key]; found || explicit[key] != true {
			t.Fatalf("unexpected flag state for %s: %v %v", key, legacy, explicit)
		}
	}
	if err := run(context.Background(), []string{"--state", state, "watch", "add", "--bad-option", "peer", "docs", source}); err == nil {
		t.Fatal("accepted an unknown watch option")
	}
	if len(requests) != 3 {
		t.Fatal("invalid options reached the daemon")
	}
}

func TestWatchHelpDoesNotRequireDaemon(t *testing.T) {
	dir := t.TempDir()
	for _, subcommand := range [][]string{{"--help"}, {"-h"}, {"add", "--help"}} {
		args := append([]string{"--state", dir, "watch"}, subcommand...)
		if err := run(context.Background(), args); err != nil {
			t.Fatalf("watch %v tried to use the daemon or failed: %v", subcommand, err)
		}
	}
}
