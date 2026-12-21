package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSyncCreateReviewCLIOnlyUsesMetadataRoute(t *testing.T) {
	pin := strings.Repeat("a", 64)
	rev := strings.Repeat("b", 64)
	var calls atomic.Int32
	var responseMode atomic.Int32
	src := t.TempDir()
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/v1/sync/review-create" ||
			r.Header.Get("Authorization") != "Bearer fixture" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 5 ||
			body["peer"] != "B" || body["target_fingerprint"] != pin || body["grant"] != "docs" ||
			body["source"] != src || body["relative_path"] != "one.txt" {
			t.Errorf("unexpected review request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "private unrelated data", 400)
			return
		}
		out := map[string]any{"peer": "B", "target_fingerprint": pin, "grant": "docs",
			"grant_revision": rev, "relative_path": "one.txt", "size_bytes": 5, "destination_state": "absent",
			"source_content_verified": false, "observed_at": "2026-12-21T12:00:00Z"}
		switch responseMode.Load() {
		case 1:
			http.Error(w, "do-not-echo-private-root", 409)
			return
		case 2:
			delete(out, "source_content_verified")
		case 3:
			out["source_content_verified"] = true
		case 4:
			out["target_fingerprint"] = rev
		case 5:
			out["grant_revision"] = ""
		case 6:
			delete(out, "size_bytes")
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer h.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	newFlags := func() *flag.FlagSet {
		f := flag.NewFlagSet("sync", flag.ContinueOnError)
		f.String("review-create", "", "")
		f.String("fingerprint", "", "")
		f.String("peer", "", "")
		f.String("grant", "", "")
		if err := f.Parse([]string{"--review-create", "one.txt", "--fingerprint", pin, "--peer", "B", "--grant", "docs"}); err != nil {
			t.Fatal(err)
		}
		return f
	}
	var out bytes.Buffer
	consumed, err := maybeSyncCreateReview(t.Context(), state, false, newFlags(), []string{src}, "B", "docs", "one.txt", pin, &out)
	if !consumed || err != nil || !strings.Contains(out.String(), "No file was sent or destination reserved") || strings.Contains(out.String(), src) {
		t.Fatalf("unexpected human review: %q %v", out.String(), err)
	}
	out.Reset()
	consumed, err = maybeSyncCreateReview(t.Context(), state, true, newFlags(), []string{src}, "B", "docs", "one.txt", pin, &out)
	var machine map[string]any
	if !consumed || err != nil || json.Unmarshal(out.Bytes(), &machine) != nil || machine["source_content_verified"] != false ||
		machine["destination_state"] != "absent" || strings.Contains(out.String(), src) {
		t.Fatalf("unexpected JSON review: %q %v", out.String(), err)
	}
	args := []string{"--state", state, "sync", "--review-create", "one.txt", "--fingerprint", pin, "--peer", "B", "--grant", "docs"}
	for _, mixed := range []string{"--delete=false", "--dry-run", "--preserve-times", "--exclude=other.txt"} {
		if err = run(t.Context(), append(append([]string{}, args...), mixed, src)); err == nil || calls.Load() != 2 {
			t.Fatalf("mixed flags were not stopped before HTTP: %v calls=%d", err, calls.Load())
		}
	}
	for _, partial := range [][]string{
		{"--review-create=one.txt", "--peer=B", "--grant=docs"},
		{"--fingerprint=" + pin, "--peer=B", "--grant=docs"},
		{"--review-create=", "--fingerprint=" + pin, "--peer=B", "--grant=docs"},
	} {
		entry := append([]string{"--state", state, "sync"}, partial...)
		if err = run(t.Context(), append(entry, src)); err == nil || calls.Load() != 2 {
			t.Fatalf("partial review fell through: %v calls=%d", err, calls.Load())
		}
	}
	if err = run(t.Context(), append(append([]string{}, args...), src)); err != nil || calls.Load() != 3 {
		t.Fatalf("CLI entry point not routed to review: %v calls=%d", err, calls.Load())
	}
	for mode := int32(1); mode <= 6; mode++ {
		responseMode.Store(mode)
		out.Reset()
		consumed, err = maybeSyncCreateReview(t.Context(), state, false, newFlags(), []string{src}, "B", "docs", "one.txt", pin, &out)
		if !consumed || err == nil || strings.Contains(err.Error(), "do-not-echo") || out.Len() != 0 || calls.Load() != 3+mode {
			t.Fatalf("response mode %d did not fail closed: %v calls=%d", mode, err, calls.Load())
		}
	}
}

func TestSyncCreateReviewFlagsCompleteAcrossShells(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		var out bytes.Buffer
		if err := writeCompletion(&out, shell); err != nil ||
			!strings.Contains(out.String(), "review-create") || !strings.Contains(out.String(), "fingerprint") {
			t.Fatalf("missing %s sync review flags: %v", shell, err)
		}
	}
}
