package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"deviceshare/internal/discovery"
)

func TestTailscaleInventoryRefreshExpiresRatherThanReturningStaleHints(t *testing.T) {
	var c tailscaleInventoryCache
	now := time.Unix(100, 0)
	calls := 0
	lookup := func(_ context.Context, port int) ([]discovery.TailscaleCandidate, error) {
		calls++
		if port != 49821 {
			t.Fatal("unexpected assumed port", port)
		}
		if calls == 2 {
			return nil, errors.New("disconnected")
		}
		return []discovery.TailscaleCandidate{{Candidate: discovery.Candidate{Name: "Laptop", Address: "100.64.0.1:49821"}}}, nil
	}
	for range 2 {
		if got := c.read(t.Context(), func() time.Time { return now }, lookup); !got.Available || len(got.Candidates) != 1 {
			t.Fatalf("missing expected hint: %+v", got)
		}
		now = now.Add(2 * time.Second)
	}
	if calls != 1 {
		t.Fatalf("tailscale CLI ran %d times within 5s window, want 1", calls)
	}
	now = now.Add(2 * time.Second) // 6s since first lookup
	if got := c.read(t.Context(), func() time.Time { return now }, lookup); got.Available || got.Candidates == nil || len(got.Candidates) != 0 || calls != 2 {
		t.Fatalf("disconnected snapshot retained data: %+v, lookups %d", got, calls)
	}
}

func TestTailscaleInventoryControlNeverWritesTrustOrQueue(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("POSIX CLI fixture")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = status ] && [ \"$2\" = --json ] || exit 1\nprintf '%s' '{\"BackendState\":\"Running\",\"Peer\":{\"first\":{\"HostName\":\"Laptop\",\"Online\":true,\"TailscaleIPs\":[\"100.64.23.9\",\"100.64.23.9\",\"fd7a:115c:a1e0::9\",\"8.8.8.8\"]}}}'\n"
	if err := os.WriteFile(filepath.Join(bin, "tailscale"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	a, _ := startDaemonPair(t)
	_, before := callControl(a, "GET", "/v1/peers", nil)
	_, jobs := callControl(a, "GET", "/v1/queue", nil)
	const path = "/v1/discovery/tailscale"
	code, body := callControl(a, "GET", path, nil)
	var got discovery.TailscaleInventory
	if code != 200 || json.Unmarshal(body, &got) != nil || !got.Available || len(got.Candidates) != 1 || got.Candidates[0].Address != "100.64.23.9:49821" || len(got.Candidates[0].AlternateAddresses) != 1 || got.Candidates[0].AlternateAddresses[0] != "[fd7a:115c:a1e0::9]:49821" {
		t.Fatalf("unexpected hints %d %s", code, body)
	}
	if code, _ := callControl(a, "GET", path+"?address=elsewhere", nil); code != 400 {
		t.Fatal("accepted a caller-provided probe target", code)
	}
	unauth := *a
	unauth.token = "invalid"
	if code, _ := callControl(&unauth, "GET", path, nil); code != 403 {
		t.Fatal("unauthenticated inventory readable", code)
	}
	if code, after := callControl(a, "GET", "/v1/peers", nil); code != 200 || !bytes.Equal(before, after) {
		t.Fatal("inventory changed paired peers")
	}
	if code, after := callControl(a, "GET", "/v1/queue", nil); code != 200 || !bytes.Equal(jobs, after) {
		t.Fatal("inventory changed queue", code)
	}
}
