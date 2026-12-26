package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"deviceshare/internal/client"
)

func cliFeatureServer(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	state := t.TempDir()
	_ = os.WriteFile(filepath.Join(state, "control.addr"), []byte(strings.TrimPrefix(srv.URL, "http://")), 0o600)
	_ = os.WriteFile(filepath.Join(state, "control.token"), []byte("tok"), 0o600)
	return state
}

func TestCLIVisibilityInternetClipboard(t *testing.T) {
	var mu sync.Mutex
	mode := "everyone"
	remote := client.RemoteState{On: true, State: "ready"}
	clip := client.SharedClipboard{On: false}
	code := 0
	state := cliFeatureServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if code != 0 {
			http.Error(w, "not available yet", code)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/visibility":
			_ = json.NewEncoder(w).Encode(map[string]string{"mode": mode})
		case "POST /v1/visibility":
			var q struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			mode = q.Mode
			_ = json.NewEncoder(w).Encode(map[string]string{"mode": mode})
		case "GET /v1/remote":
			_ = json.NewEncoder(w).Encode(remote)
		case "POST /v1/remote":
			var q struct {
				On bool `json:"on"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			remote.On = q.On
			if q.On {
				remote.State = "connecting"
			} else {
				remote.State = "off"
			}
			_ = json.NewEncoder(w).Encode(remote)
		case "GET /v1/clipboard/shared":
			_ = json.NewEncoder(w).Encode(clip)
		case "POST /v1/clipboard/shared":
			var q struct {
				On bool `json:"on"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			clip.On = q.On
			_ = json.NewEncoder(w).Encode(clip)
		}
	})

	var out bytes.Buffer
	if err := runVisibility(context.Background(), state, false, nil, &out); err != nil || strings.TrimSpace(out.String()) != "Everyone nearby" {
		t.Fatalf("visibility get: %q %v", out.String(), err)
	}
	out.Reset()
	if err := runVisibility(context.Background(), state, false, []string{"mine"}, &out); err != nil || strings.TrimSpace(out.String()) != "My devices" {
		t.Fatalf("visibility mine: %q %v", out.String(), err)
	}
	out.Reset()
	if err := runVisibility(context.Background(), state, true, []string{"off"}, &out); err != nil || strings.TrimSpace(out.String()) != `{"mode":"off"}` {
		t.Fatalf("visibility off json: %q %v", out.String(), err)
	}
	if err := runVisibility(context.Background(), state, false, []string{"bad"}, &out); err == nil {
		t.Fatal("accepted invalid visibility arg")
	}

	out.Reset()
	if err := runInternet(context.Background(), state, false, nil, &out); err != nil || strings.TrimSpace(out.String()) != "Ready" {
		t.Fatalf("internet get: %q %v", out.String(), err)
	}
	out.Reset()
	if err := runInternet(context.Background(), state, false, []string{"off"}, &out); err != nil || strings.TrimSpace(out.String()) != "Off" {
		t.Fatalf("internet off: %q %v", out.String(), err)
	}
	if err := runInternet(context.Background(), state, false, []string{"maybe"}, &out); err == nil {
		t.Fatal("accepted invalid internet arg")
	}

	out.Reset()
	if err := runSharedClipboard(context.Background(), state, false, nil, &out); err != nil || strings.TrimSpace(out.String()) != "Off" {
		t.Fatalf("clipboard get: %q %v", out.String(), err)
	}
	out.Reset()
	if err := runSharedClipboard(context.Background(), state, false, []string{"on"}, &out); err != nil || strings.TrimSpace(out.String()) != "On" {
		t.Fatalf("clipboard on: %q %v", out.String(), err)
	}

	// 501 plain message and engine not running.
	mu.Lock()
	code = http.StatusNotImplemented
	mu.Unlock()
	if err := runInternet(context.Background(), state, false, nil, &out); err == nil || err.Error() != "This isn't available yet." {
		t.Fatalf("expected plain 501 error, got %v", err)
	}
	if err := runVisibility(context.Background(), t.TempDir(), false, nil, &out); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("expected not running error, got %v", err)
	}
}

func TestCLIPhoneLink(t *testing.T) {
	var guest *client.GuestPage
	state := cliFeatureServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/guest":
			if guest == nil {
				_, _ = w.Write([]byte("null"))
				return
			}
			_ = json.NewEncoder(w).Encode(guest)
		case "POST /v1/guest":
			guest = &client.GuestPage{
				URL:     "http://192.168.1.20:49880/g/xyz",
				Expires: time.Now().Add(10 * time.Minute),
				Files:   []string{"notes.txt"},
				Visited: true,
			}
			_ = json.NewEncoder(w).Encode(guest)
		case "DELETE /v1/guest":
			guest = nil
			w.WriteHeader(http.StatusNoContent)
		}
	})

	var out bytes.Buffer
	if err := runPhone(context.Background(), state, false, nil, &out); err != nil || !strings.Contains(out.String(), "No phone link is open.") {
		t.Fatalf("phone empty: %q %v", out.String(), err)
	}
	out.Reset()
	if err := runPhone(context.Background(), state, false, []string{"open", "/tmp/notes.txt"}, &out); err != nil {
		t.Fatalf("phone open: %v", err)
	}
	got := out.String()
	for _, want := range []string{"http://192.168.1.20:49880/g/xyz", "Opened by a phone", "notes.txt", "█"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in phone output:\n%s", want, got)
		}
	}
	out.Reset()
	if err := runPhone(context.Background(), state, false, []string{"close"}, &out); err != nil || !strings.Contains(out.String(), "closed") {
		t.Fatalf("phone close: %q %v", out.String(), err)
	}
}

func TestCLISendLocalSendFallback(t *testing.T) {
	var homeCalls, lsCalls int
	state := cliFeatureServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/send":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["peer"] == "PairedDesk" {
				_, _ = w.Write([]byte(`{"id":"medrop-1"}`))
				return
			}
			http.Error(w, "unknown peer", http.StatusBadRequest)
		case "GET /v1/home":
			homeCalls++
			_, _ = w.Write([]byte(`{"nearby":[{"name":"Pixel","app":"localsend","id":"ls-1"},{"name":"Twin","app":"localsend","id":"ls-2"},{"name":"Twin","app":"localsend","id":"ls-3"}]}`))
		case "POST /v1/localsend/send":
			lsCalls++
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"ls-job-9"}`))
		}
	})

	// Paired device wins without touching /v1/home.
	var out bytes.Buffer
	if err := sendWithLocalSendFallback(context.Background(), state, true, "PairedDesk", []string{"/tmp/a"}, "", "file", false, &out); err != nil {
		t.Fatalf("paired send: %v", err)
	}
	if homeCalls != 0 || lsCalls != 0 {
		t.Fatalf("paired send should not query nearby: home=%d ls=%d", homeCalls, lsCalls)
	}

	// LocalSend fallback by case-insensitive name.
	out.Reset()
	if err := sendWithLocalSendFallback(context.Background(), state, true, "pixel", nil, "hi", "text", false, &out); err != nil {
		t.Fatalf("localsend text fallback: %v", err)
	}
	if lsCalls != 1 || strings.TrimSpace(out.String()) != `{"id":"ls-job-9"}` {
		t.Fatalf("unexpected localsend output: %q calls=%d", out.String(), lsCalls)
	}

	// Ambiguous LocalSend name fails closed.
	if err := sendWithLocalSendFallback(context.Background(), state, true, "Twin", []string{"/tmp/a"}, "", "file", false, &out); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Fatalf("expected ambiguity error, got %v", err)
	}

	// --include-hidden rejected for LocalSend.
	if err := sendWithLocalSendFallback(context.Background(), state, true, "Pixel", []string{"/tmp/a"}, "", "file", true, &out); err == nil {
		t.Fatal("expected include-hidden error for LocalSend")
	}

	// Unknown device not in LocalSend returns original error.
	if err := sendWithLocalSendFallback(context.Background(), state, true, "Ghost", []string{"/tmp/a"}, "", "file", false, &out); err == nil {
		t.Fatal("expected error for unknown device")
	}
}

func TestCLIIncomingPromptOmitsEmptyLocalSendIdentity(t *testing.T) {
	id := strings.Repeat("a", 64)
	n := client.IncomingNotice{
		ID:             id,
		Peer:           "Phone (LocalSend)",
		TransferKey:    "localsend-" + id,
		Name:           "photo.jpg",
		Kind:           "file",
		ConflictPolicy: "rename",
		State:          "pending",
		Expires:        time.Now().Add(time.Minute),
	}
	p := incomingPrompt(n, "approve")
	if strings.Contains(p, "Fingerprint:") || strings.Contains(p, "SHA-256:") || strings.Contains(p, "Paired peer:") {
		t.Fatalf("unexpected identity fields in LocalSend prompt:\n%s", p)
	}
}
