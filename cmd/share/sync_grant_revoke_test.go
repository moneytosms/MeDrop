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
	"sync/atomic"
	"testing"
)

func TestReviewedSyncGrantRevocationNeverFallsBack(t *testing.T) {
	revision := strings.Repeat("a", 64)
	var exact, legacy, status atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing loopback authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "DELETE /v1/sync/grants/docs":
			legacy.Add(1)
		case "POST /v1/sync/revoke-grant":
			exact.Add(1)
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 2 ||
				body["name"] != "docs" || body["expected_revision"] != revision || r.URL.RawQuery != "" {
				t.Error("expected exact name and revision in request body")
			}
			switch code := status.Load(); code {
			case http.StatusOK:
			case http.StatusAccepted:
				fmt.Fprint(w, `{"ok":false}`)
				return
			default:
				http.Error(w, "private daemon failure", int(code))
				return
			}
		default:
			t.Errorf("unexpected route %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	runRevoke := func(args ...string) error {
		return run(context.Background(), append([]string{"--state", state, "sync-grants", "revoke"}, args...))
	}
	for _, args := range [][]string{
		{"--revision"}, {"--revision", "x", "docs"}, {"--revision", revision, "../docs"},
		{"--revision", revision, "docs", "other"}, {"--unknown"}, {"docs", "--revision", revision},
	} {
		if err := runRevoke(args...); err == nil {
			t.Errorf("accepted invalid revoke syntax %v", args)
		}
	}
	if exact.Load() != 0 || legacy.Load() != 0 {
		t.Fatal("invalid inputs reached the daemon")
	}
	for _, code := range []int32{http.StatusNotFound, http.StatusConflict, http.StatusAccepted, http.StatusOK} {
		status.Store(code)
		err := runRevoke("--revision", strings.ToUpper(revision), "docs")
		if code == http.StatusOK {
			if err != nil {
				t.Fatal(err)
			}
		} else if err == nil || strings.Contains(err.Error(), "private daemon failure") {
			t.Fatalf("unconfirmed or private result: %v", err)
		}
	}
	if exact.Load() != 4 || legacy.Load() != 0 {
		t.Fatal("guarded revoke switched routes")
	}
	if err := runRevoke("docs"); err != nil || legacy.Load() != 1 {
		t.Fatalf("explicit name-only compatibility changed: %v", err)
	}
}
