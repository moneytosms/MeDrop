package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testFeaturesApp(t *testing.T, handler http.HandlerFunc) *App {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	state := t.TempDir()
	addr := strings.TrimPrefix(srv.URL, "http://")
	if err := os.WriteFile(filepath.Join(state, "control.addr"), []byte(addr), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "control.token"), []byte("test-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &App{state: state}
}

func TestBlockedPeersAndUnblock(t *testing.T) {
	pin := strings.Repeat("a", 64)
	rev := strings.Repeat("b", 64)
	now := time.Now().UTC().Truncate(time.Second)
	var gotBody map[string]string
	var gotAuth string
	var gotMethod, gotPath string

	app := testFeaturesApp(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/peers/blocked":
			_ = json.NewEncoder(w).Encode([]BlockedPeer{
				{Name: "Old phone", Fingerprint: pin, Revision: rev, BlockedAt: now},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/peers/unblock":
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"fingerprint": pin, "revision": rev, "unblocked": true})
		default:
			http.NotFound(w, r)
		}
	})

	rows, err := app.BlockedPeers()
	if err != nil {
		t.Fatalf("BlockedPeers failed: %v", err)
	}
	if gotMethod != http.MethodGet || gotPath != "/v1/peers/blocked" || gotAuth != "Bearer test-token" {
		t.Fatalf("unexpected request: %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}
	if len(rows) != 1 || rows[0].Name != "Old phone" || rows[0].Fingerprint != pin || rows[0].Revision != rev || !rows[0].BlockedAt.Equal(now) {
		t.Fatalf("unexpected rows: %+v", rows)
	}

	if err := app.UnblockPeer(pin, rev); err != nil {
		t.Fatalf("UnblockPeer failed: %v", err)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/peers/unblock" || gotAuth != "Bearer test-token" {
		t.Fatalf("unexpected unblock request: %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}
	if gotBody["fingerprint"] != pin || gotBody["revision"] != rev {
		t.Fatalf("unexpected unblock payload: %+v", gotBody)
	}
}

func TestBlockedPeersNullReturnsEmptySlice(t *testing.T) {
	app := testFeaturesApp(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("null"))
	})
	rows, err := app.BlockedPeers()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rows == nil || len(rows) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", rows)
	}
}

func TestBlockedPeersFailurePaths(t *testing.T) {
	pin := strings.Repeat("c", 64)
	rev := strings.Repeat("d", 64)

	t.Run("rejects invalid fingerprint or revision before calling daemon", func(t *testing.T) {
		called := false
		app := testFeaturesApp(t, func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		})
		cases := [][2]string{
			{"", rev},
			{pin, ""},
			{strings.Repeat("A", 64), rev},
			{pin, strings.Repeat("B", 64)},
			{"short", rev},
			{pin, strings.Repeat("z", 64)},
		}
		for _, tc := range cases {
			if err := app.UnblockPeer(tc[0], tc[1]); err == nil {
				t.Fatalf("expected error for %q %q", tc[0], tc[1])
			}
		}
		if called {
			t.Fatal("daemon should not be called for invalid inputs")
		}
	})

	t.Run("surfaces 409 conflict on stale revision", func(t *testing.T) {
		app := testFeaturesApp(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "blocked identity changed; reload before unblocking", http.StatusConflict)
		})
		err := app.UnblockPeer(pin, rev)
		var he *daemonHTTPError
		if !errors.As(err, &he) || he.Status != http.StatusConflict {
			t.Fatalf("expected 409 daemonHTTPError, got %v", err)
		}
	})

	t.Run("handles garbage JSON", func(t *testing.T) {
		app := testFeaturesApp(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("{not json"))
		})
		if _, err := app.BlockedPeers(); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
	})

	t.Run("handles missing daemon", func(t *testing.T) {
		app := &App{state: t.TempDir()}
		if _, err := app.BlockedPeers(); err == nil {
			t.Fatal("expected error when control files are missing")
		}
		if err := app.UnblockPeer(pin, rev); err == nil {
			t.Fatal("expected error when control files are missing")
		}
	})

	t.Run("handles 501 not available yet", func(t *testing.T) {
		app := testFeaturesApp(t, func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "not available yet", http.StatusNotImplemented)
		})
		_, err := app.BlockedPeers()
		var he *daemonHTTPError
		if !errors.As(err, &he) || he.Status != http.StatusNotImplemented {
			t.Fatalf("expected 501 daemonHTTPError, got %v", err)
		}
	})
}
