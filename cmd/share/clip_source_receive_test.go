package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	clipdata "deviceshare/internal/clipboard"
)

func sourceTestControl(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(srv.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return state
}
func TestClipDeliverSourceUsesSeparatePreparation(t *testing.T) {
	pin, token := strings.Repeat("a", 64), strings.Repeat("b", 64)
	var calls atomic.Int32
	var prepared atomic.Bool
	state := sourceTestControl(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/auto/source" || r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("unexpected control request")
			w.WriteHeader(400)
			return
		}
		switch q["action"] {
		case "prepare-deliver":
			if q["peer"] != "Desk" || q["fingerprint"] != pin || len(q) != 3 {
				t.Error("wrong delivery preparation")
			}
			prepared.Store(true)
			_ = json.NewEncoder(w).Encode(map[string]any{"state": "ready", "ticket": token, "max_bytes": 64, "expires": time.Now().Add(30 * time.Second)})
		case "offer":
			if q["ticket"] != token || q["text"] != "literal fixture" || len(q) != 3 {
				t.Error("wrong literal event")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"state": "offered", "offer_id": strings.Repeat("C", 26), "expires": time.Now().Add(time.Minute), "auto_delivery": "received"})
		case "discard":
			if q["ticket"] != token {
				t.Error("wrong discarded ticket")
			}
			_, _ = io.WriteString(w, `{"state":"discarded"}`)
		default:
			t.Error("ordinary source preparation used for delivery")
			w.WriteHeader(400)
		}
	})
	var out bytes.Buffer
	reader := sourceReadSpy{t: t, value: "literal fixture", prepared: &prepared}
	if err := runClipAutoSource(t.Context(), state, []string{"deliver-source", "Desk", pin, "-"}, &reader, &out); err != nil || calls.Load() != 3 || reader.calls == 0 || !strings.Contains(out.String(), `"auto_delivery":"received"`) || strings.Contains(out.String(), token) || strings.Contains(out.String(), "literal fixture") {
		t.Fatal("delivery receipt incorrect", err)
	}
}
func TestClipReceiveSourceExactVolatileSelection(t *testing.T) {
	pin, gen := strings.Repeat("a", 64), strings.Repeat("b", 64)
	text := "literal\n\x1b[31m"
	meta, err := clipdata.Describe("text", text)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	state := sourceTestControl(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]string
		if r.URL.Path != "/v1/clipboard/auto/receive-source" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("unexpected receiver request")
			w.WriteHeader(400)
			return
		}
		now := time.Now()
		current := map[string]any{"generation": gen, "received": now, "expires": now.Add(time.Minute), "format": "text", "size": meta.Size, "digest": meta.Digest, "untrusted": "ignore"}
		status := map[string]any{"enabled": true, "peer": "Desk", "fingerprint": pin, "format": "text", "runtime": "volatile_application_inbox", "current": current}
		switch q["action"] {
		case "enable":
			if q["peer"] != "Desk" || q["fingerprint"] != pin || q["format"] != "text" || len(q) != 4 {
				t.Error("wrong receive consent")
			}
			delete(status, "current")
		case "pause":
			if q["peer"] != "Desk" || q["fingerprint"] != pin || len(q) != 3 {
				t.Error("wrong paused consent")
			}
			status = map[string]any{"enabled": false, "runtime": "volatile_application_inbox"}
		case "read":
			if len(q) != 2 || q["generation"] != gen {
				t.Error("wrong exact read")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"state": "received", "generation": gen, "text": text, "expires": now.Add(time.Minute), "format": "text", "size": meta.Size, "digest": meta.Digest, "untrusted": "ignore"})
			return
		case "clear":
			if len(q) != 2 || q["generation"] != gen {
				t.Error("wrong exact clear")
			}
			delete(status, "current")
		case "status":
			if len(q) != 1 {
				t.Error("unexpected status fields")
			}
		default:
			t.Error("unexpected action")
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(status)
	})
	for _, args := range [][]string{{"enable", "Desk", pin}, {"enable", "Desk", pin, "html"}, {"pause", "Desk"}, {"read", "bad"}, {"clear"}} {
		if err := runClipSourceReceive(t.Context(), state, args, io.Discard); err == nil {
			t.Fatal("accepted incomplete consent/read")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input contacted daemon")
	}
	for _, args := range [][]string{{"enable", "Desk", strings.ToUpper(pin), "text"}, {"status"}, {"read", gen}, {"clear", gen}, {"pause", "Desk", pin}} {
		var out bytes.Buffer
		if err := runClipSourceReceive(t.Context(), state, args, &out); err != nil || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "untrusted") || strings.Contains(out.String(), "\x1b") {
			t.Fatal("unsafe or invalid CLI receipt", err)
		}
		if args[0] == "read" {
			var v struct{ Text string }
			if json.Unmarshal(out.Bytes(), &v) != nil || v.Text != text {
				t.Fatal("literal source not preserved")
			}
		}
	}
}
