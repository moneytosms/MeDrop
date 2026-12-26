package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func featureTestServer(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	state := t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "control.addr"), []byte(strings.TrimPrefix(srv.URL, "http://")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "control.token"), []byte("tok"), 0o600); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestVisibilityCallsAndFailures(t *testing.T) {
	var mode string
	state := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/visibility" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			var q struct {
				Mode string `json:"mode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&q)
			mode = q.Mode
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"mode": mode})
	})

	mode = "everyone"
	got, err := GetVisibility(context.Background(), state)
	if err != nil || got != "everyone" {
		t.Fatalf("GetVisibility: %q %v", got, err)
	}
	got, err = SetVisibility(context.Background(), state, "mine")
	if err != nil || got != "mine" {
		t.Fatalf("SetVisibility: %q %v", got, err)
	}
	if _, err := SetVisibility(context.Background(), state, "bogus"); err == nil {
		t.Fatal("accepted invalid visibility mode")
	}

	// Engine not running.
	if _, err := GetVisibility(context.Background(), t.TempDir()); !IsUnreachable(err) {
		t.Fatalf("expected unreachable error, got %v", err)
	}

	// 501 not available yet.
	s501 := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not available yet", http.StatusNotImplemented)
	})
	if _, err := SetVisibility(context.Background(), s501, "off"); !IsNotAvailable(err) {
		t.Fatalf("expected IsNotAvailable, got %v", err)
	}

	// Invalid mode returned by server.
	sBad := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"mode":"weird"}`))
	})
	if _, err := GetVisibility(context.Background(), sBad); err == nil {
		t.Fatal("accepted invalid mode from server")
	}
}

func TestRemoteAndClipboardCalls(t *testing.T) {
	state := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/remote":
			_, _ = w.Write([]byte(`{"on":true,"state":"ready"}`))
		case "POST /v1/remote":
			_, _ = w.Write([]byte(`{"on":false,"state":"off"}`))
		case "GET /v1/clipboard/shared":
			_, _ = w.Write([]byte(`{"on":true,"last":{"from":"Phone","kind":"text","at":"2026-12-26T00:00:00Z"}}`))
		case "POST /v1/clipboard/shared":
			// Empty 200 falls back to requested boolean.
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	})

	rem, err := GetRemote(context.Background(), state)
	if err != nil || !rem.On || rem.State != RemoteReady {
		t.Fatalf("GetRemote: %+v %v", rem, err)
	}
	rem, err = SetRemote(context.Background(), state, false)
	if err != nil || rem.On || rem.State != RemoteOff {
		t.Fatalf("SetRemote: %+v %v", rem, err)
	}
	cb, err := GetSharedClipboard(context.Background(), state)
	if err != nil || !cb.On || cb.Last == nil || cb.Last.From != "Phone" {
		t.Fatalf("GetSharedClipboard: %+v %v", cb, err)
	}
	cb, err = SetSharedClipboard(context.Background(), state, false)
	if err != nil || cb.On {
		t.Fatalf("SetSharedClipboard empty fallback: %+v %v", cb, err)
	}

	sBad := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"on":true,"state":"unknown"}`))
	})
	if _, err := GetRemote(context.Background(), sBad); err == nil {
		t.Fatal("accepted invalid remote state")
	}

	s501 := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not available yet", http.StatusNotImplemented)
	})
	if _, err := GetSharedClipboard(context.Background(), s501); !IsNotAvailable(err) {
		t.Fatalf("expected 501 for clipboard, got %v", err)
	}
}

func TestGuestCallsAndValidation(t *testing.T) {
	var sawEmptyArray bool
	exp := time.Now().Add(10 * time.Minute).UTC().Truncate(time.Second)
	state := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/guest":
			_, _ = w.Write([]byte("null"))
		case "POST /v1/guest":
			var raw map[string]json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&raw)
			if string(raw["paths"]) == "[]" {
				sawEmptyArray = true
			}
			_ = json.NewEncoder(w).Encode(GuestPage{URL: "http://192.168.1.10:49900/g/abc", Expires: exp, Files: []string{}, Visited: false})
		case "DELETE /v1/guest":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	})

	g, err := GetGuest(context.Background(), state)
	if err != nil || g != nil {
		t.Fatalf("GetGuest null: %+v %v", g, err)
	}
	g, err = OpenGuest(context.Background(), state, nil)
	if err != nil || g == nil || !sawEmptyArray {
		t.Fatalf("OpenGuest empty paths: g=%+v sawEmpty=%v err=%v", g, sawEmptyArray, err)
	}
	if err := CloseGuest(context.Background(), state); err != nil {
		t.Fatalf("CloseGuest: %v", err)
	}

	// Reject javascript: or control chars in guest URL.
	for _, bad := range []string{`{"url":"javascript:alert(1)"}`, `{"url":"http://127.0.0.1/\u001b[31m"}`, `{"url":"not-a-url"}`} {
		s := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(bad))
		})
		if _, err := GetGuest(context.Background(), s); err == nil {
			t.Fatalf("accepted unsafe guest URL %s", bad)
		}
	}
}

func TestLocalSendAndNearbyCalls(t *testing.T) {
	state := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/localsend/send":
			var req struct {
				ID    string   `json:"id"`
				Paths []string `json:"paths"`
				Text  string   `json:"text"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID != "ls-1" {
				http.Error(w, "bad id", http.StatusBadRequest)
				return
			}
			if len(req.Paths) > 0 && req.Text != "" {
				http.Error(w, "invalid sources", http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"job-42"}`))
		case "GET /v1/home":
			_, _ = w.Write([]byte(`{"nearby":[{"name":"Pixel","address":"192.168.1.5:53317","app":"localsend","id":"ls-1"}]}`))
		default:
			http.Error(w, "device not found", http.StatusNotFound)
		}
	})

	id, err := SendLocalSend(context.Background(), state, "ls-1", []string{"/tmp/a.txt"}, "")
	if err != nil || id != "job-42" {
		t.Fatalf("SendLocalSend file: %q %v", id, err)
	}
	id, err = SendLocalSend(context.Background(), state, "ls-1", nil, "hello")
	if err != nil || id != "job-42" {
		t.Fatalf("SendLocalSend text: %q %v", id, err)
	}
	if _, err := SendLocalSend(context.Background(), state, "ls-1", []string{"/tmp/a"}, "hi"); err == nil {
		t.Fatal("accepted both paths and text")
	}
	if _, err := SendLocalSend(context.Background(), state, "", nil, "hi"); err == nil {
		t.Fatal("accepted empty device id")
	}
	if _, err := SendLocalSend(context.Background(), state, "ls-1", nil, ""); err == nil {
		t.Fatal("accepted empty payload")
	}
	nearby, err := NearbyDevices(context.Background(), state)
	if err != nil || len(nearby) != 1 || nearby[0].App != "localsend" || nearby[0].ID != "ls-1" {
		t.Fatalf("NearbyDevices: %+v %v", nearby, err)
	}

	sMissing := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "device not found", http.StatusNotFound)
	})
	if _, err := SendLocalSend(context.Background(), sMissing, "ls-gone", nil, "hi"); err == nil {
		t.Fatal("expected device gone error")
	}
	sEmptyID := featureTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":""}`))
	})
	if _, err := SendLocalSend(context.Background(), sEmptyID, "ls-1", nil, "hi"); err == nil {
		t.Fatal("accepted empty job id")
	}
}
