package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSyncCreateResultNeverFallsBackToApply(t *testing.T) {
	id, pin := strings.Repeat("b", 32), strings.Repeat("a", 64)
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/sync/create-result" || r.Header.Get("X-Sync-Create-Token") != "" {
			t.Error("CLI sent a write or non-result request")
		}
		fmt.Fprint(w, `{"state":"unknown"}`)
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	base := []string{"--state", state, "sync", "--create-result", id, "--peer", "paired", "--fingerprint", pin}
	for _, more := range [][]string{{"--apply-create", "name"}, {"--dry-run=false"}, {"--grant", "docs"}, {"source"}} {
		if err := run(ctx, append(append([]string(nil), base...), more...)); err == nil {
			t.Errorf("accepted conflicting arguments: %v", more)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid command made a request")
	}
	if err := run(ctx, base); err != nil {
		t.Fatal(err)
	}

	opts := flag.NewFlagSet("sync", flag.ContinueOnError)
	opt := opts.String("create-result", "", "")
	if err := opts.Parse([]string{"--create-result", id}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	consumed, err := maybeSyncCreateResult(ctx, state, false, opts, nil, "paired", pin, *opt, &out)
	if !consumed || err != nil || !strings.Contains(out.String(), "This does not mean the file was not created") {
		t.Fatalf("unexpected human output %q, %v", out.String(), err)
	}
	out.Reset()
	consumed, err = maybeSyncCreateResult(ctx, state, true, opts, nil, "paired", pin, *opt, &out)
	if !consumed || err != nil || out.String() != "{\"state\":\"unknown\"}\n" {
		t.Fatalf("unexpected JSON output %q, %v", out.String(), err)
	}
	if calls.Load() != 3 {
		t.Fatal("unexpected request count")
	}
}
