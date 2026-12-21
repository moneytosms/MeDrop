package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const fixturePendingPeer = "Receiver"
const fixturePendingPin = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
const fixturePendingGen = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

func TestClipboardPendingExactReadAndSingleDecline(t *testing.T) {
	var checks, declines atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-auth" {
			t.Error("runtime request not authenticated")
		}
		switch r.URL.Path {
		case "/v1/peers":
			if r.Method != http.MethodGet {
				t.Error("unexpected peer method")
			}
			_, _ = fmt.Fprintf(w, `[{"name":%q,"fingerprint":%q}]`, fixturePendingPeer, fixturePendingPin)
		case "/v1/clipboard/pending", "/v1/clipboard/decline-pending":
			var body map[string]string
			if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&body) != nil ||
				body["peer"] != fixturePendingPeer || body["target_fingerprint"] != fixturePendingPin {
				t.Error("wrong peer or pin in request")
			}
			if r.URL.Path == "/v1/clipboard/pending" {
				checks.Add(1)
				if len(body) != 2 {
					t.Error("pending was not a metadata-only request")
				}
				_, _ = fmt.Fprintf(w, `{"state":"pending","generation":%q}`, fixturePendingGen)
			} else {
				declines.Add(1)
				if len(body) != 3 || body["generation"] != fixturePendingGen {
					t.Error("decline not bound to checked generation")
				}
				_, _ = io.WriteString(w, `{"state":"declined"}`)
			}
		default:
			t.Errorf("unexpected request (no fallback allowed): %s", r.URL.Path)
			http.Error(w, "unsupported", http.StatusNotFound)
		}
	}))
	defer s.Close()
	o := CheckClipboardPending(t.Context(), clipboardPendingFixtureState(t, s), fixturePendingPeer)
	if o == nil || o.PeerLabel() != `"Receiver"` || checks.Load() != 1 || declines.Load() != 0 {
		t.Fatal("metadata check absent or destructive")
	}
	copied := *o
	for _, v := range []any{o, copied} {
		for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
			if got := fmt.Sprintf(form, v); strings.Contains(got, fixturePendingGen) || strings.Contains(got, fixturePendingPin) {
				t.Fatal("handle exposes private fields via formatting")
			}
		}
		if wire, err := json.Marshal(v); err != nil || string(wire) != "null" {
			t.Fatal("handle is not JSON-opaque")
		}
	}
	var wg sync.WaitGroup
	var confirmed atomic.Int32
	for i := range 16 {
		wg.Go(func() {
			h := o
			if i%2 == 0 {
				h = &copied
			}
			if h.Decline(t.Context()) {
				confirmed.Add(1)
			}
		})
	}
	wg.Wait()
	if confirmed.Load() != 1 || declines.Load() != 1 || o.Decline(t.Context()) {
		t.Fatal("more than one decline attempted or no confirmation")
	}
}

func TestClipboardPendingUnknownAndNoFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"older", 404, fixturePendingGen},
		{"otherSuccess", 201, `{"state":"pending","generation":"` + fixturePendingGen + `"}`},
		{"unknown", 200, `{"state":"unknown"}`},
		{"null", 200, `{"state":"pending","generation":null}`},
		{"trailing", 200, `{"state":"pending","generation":"` + fixturePendingGen + `"}{}`},
		{"dupe", 200, `{"state":"unknown","state":"pending","generation":"` + fixturePendingGen + `"}`},
		{"capital", 200, `{"State":"pending","generation":"` + fixturePendingGen + `"}`},
		{"upperhex", 200, `{"state":"pending","generation":"` + strings.ToUpper(fixturePendingGen) + `"}`},
		{"unsafeExtra", 200, `{"state":"pending","generation":"` + fixturePendingGen + `","text":"unexpected"}`},
		{"oversized", 200, `{"state":"pending","generation":"` + fixturePendingGen + `"}` + strings.Repeat(" ", 1024)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/peers":
					_, _ = fmt.Fprintf(w, `[{"name":%q,"fingerprint":%q}]`, fixturePendingPeer, fixturePendingPin)
				case "/v1/clipboard/pending":
					w.WriteHeader(tc.code)
					_, _ = io.WriteString(w, tc.body)
				default:
					t.Error("unexpected fallback")
				}
			}))
			defer s.Close()
			if got := CheckClipboardPending(t.Context(), clipboardPendingFixtureState(t, s), fixturePendingPeer); got != nil {
				t.Fatal("unknown exposed as pending")
			}
		})
	}
	if CheckClipboardPending(t.Context(), t.TempDir(), fixturePendingPeer) != nil {
		t.Fatal("offline exposed as pending")
	}
}

func TestClipboardPendingDeclineUnknownConsumesPermit(t *testing.T) {
	for _, reply := range []string{`{"state":"unknown"}`, `{"state":"declined","generation":"` + fixturePendingGen + `"}`, "private " + fixturePendingGen} {
		var attempts atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/clipboard/decline-pending" {
				t.Error("unexpected fallback")
			}
			attempts.Add(1)
			_, _ = io.WriteString(w, reply)
		}))
		o := &PendingClipboardOffer{attempt: &pendingClipboardAttempt{state: clipboardPendingFixtureState(t, s), peer: "a\x1b[31m", pin: fixturePendingPin, generation: fixturePendingGen}}
		if o.PeerLabel() != `"a\x1b[31m"` || o.Decline(t.Context()) || o.Decline(context.Background()) || attempts.Load() != 1 {
			t.Fatal("unsafe prompt, false confirmation, or retry")
		}
		s.Close()
	}
}

func clipboardPendingFixtureState(t *testing.T, s *httptest.Server) string {
	t.Helper()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture-auth"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestClipboardPendingPinnedNeverResolvesRepairedAlias(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/pending" {
			t.Error("pinned check attempted to resolve alias or mutate clipboard")
			http.Error(w, "unsupported", http.StatusNotFound)
			return
		}
		var req map[string]string
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req) != 2 ||
			req["peer"] != fixturePendingPeer || req["target_fingerprint"] != fixturePendingPin {
			t.Error("pinned check did not use original reviewed fingerprint")
		}
		// The broker's current alias now points to another device.
		_, _ = io.WriteString(w, `{"state":"unknown"}`)
	}))
	defer s.Close()
	state := clipboardPendingFixtureState(t, s)
	for _, invalid := range []string{"", "short", strings.ToUpper(fixturePendingPin), strings.Repeat("g", 64)} {
		if CheckClipboardPendingPinned(t.Context(), state, fixturePendingPeer, invalid) != nil {
			t.Fatal("invalid pin produced a handle")
		}
	}
	if requests.Load() != 0 || CheckClipboardPendingPinned(t.Context(), state, fixturePendingPeer, fixturePendingPin) != nil || requests.Load() != 1 {
		t.Fatal("pin validation or re-pair handling failed")
	}
}
