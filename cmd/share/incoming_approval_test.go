package main

import (
	"bytes"
	"context"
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

	"deviceshare/internal/client"
	tea "github.com/charmbracelet/bubbletea"
)

func TestIncomingCLIExactReview(t *testing.T) {
	state := t.TempDir()
	pin := strings.Repeat("a", 64)
	id := strings.Repeat("b", 64)
	notice := client.IncomingNotice{ID: id, Peer: "desk\x1b[0m", Fingerprint: pin, TransferKey: pin + "-" + strings.Repeat("c", 64) + "-0", Name: "a.txt", Kind: "file", Digest: strings.Repeat("d", 64), Size: 4, ConflictPolicy: "replace", State: "pending", Expires: time.Now().Add(time.Minute)}
	var requests atomic.Int32
	var wrong atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/incoming":
			json.NewEncoder(w).Encode([]client.IncomingNotice{notice})
		case "POST /v1/incoming/decision":
			requests.Add(1)
			var p map[string]string
			if json.NewDecoder(r.Body).Decode(&p) != nil || p["id"] != id || p["action"] != "approve" || len(p) != 2 {
				t.Error("wrong decision")
			}
			resultID := id
			if wrong.Load() {
				resultID = pin
			}
			json.NewEncoder(w).Encode(map[string]string{"id": resultID, "state": "approved"})
		default:
			t.Error("unexpected request")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	approve := false
	reviewed := 0
	confirm := func(_ context.Context, _ io.Reader, _ io.Writer, n client.IncomingNotice, a string) bool {
		reviewed++
		s := incomingPrompt(n, a)
		if n.ID != id || strings.Contains(s, "\x1b") || !strings.Contains(s, pin) || !strings.Contains(s, n.Digest) || !strings.Contains(s, "overwrite") {
			t.Error("incorrect or unsafe review")
		}
		return approve
	}
	var out bytes.Buffer
	run := func(machine, interactive bool, args ...string) error {
		out.Reset()
		return runIncoming(t.Context(), state, machine, interactive, args, strings.NewReader(""), &out, confirm)
	}
	if e := run(true, false, "list"); e != nil || !strings.Contains(out.String(), id) {
		t.Fatal("json list unavailable", e)
	}
	if e := run(false, false, "list"); e != nil || strings.Contains(out.String(), "\x1b") {
		t.Fatal("unsafe list", e)
	}
	if e := run(true, true, "approve", id); e == nil || requests.Load() != 0 || reviewed != 0 {
		t.Fatal("machine approval")
	}
	if e := run(false, false, "approve", id); e == nil || requests.Load() != 0 || reviewed != 0 {
		t.Fatal("blind approval")
	}
	if e := run(false, true, "approve", id); e != nil || requests.Load() != 0 || reviewed != 1 {
		t.Fatal("cancellation failed", e)
	}
	approve = true
	if e := run(false, true, "approve", id); e != nil || requests.Load() != 1 || !strings.Contains(out.String(), "confirmed") {
		t.Fatal("reviewed approval failed", e)
	}
	wrong.Store(true)
	if e := run(false, true, "approve", id); e == nil || strings.Contains(out.String(), "confirmed") {
		t.Fatal("accepted malformed receipt")
	}
	if e := run(false, true, "approve", pin); e == nil || requests.Load() != 2 {
		t.Fatal("stale selection used")
	}
}
func TestIncomingConfirmRejectsPasteAndAlt(t *testing.T) {
	m := incomingConfirmation{syncCreateConfirmation{prompt: "review", action: "approve exact request"}}
	v, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m = v.(incomingConfirmation)
	for _, k := range []tea.KeyMsg{{Type: tea.KeyRunes, Runes: []rune{'y'}, Paste: true}, {Type: tea.KeyRunes, Runes: []rune{'y'}, Alt: true}} {
		v, c := m.Update(k)
		if c != nil || v.(incomingConfirmation).yes {
			t.Fatal("modified key accepted")
		}
	}
	v, c := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if c == nil || !v.(incomingConfirmation).yes {
		t.Fatal("literal approval failed")
	}
}
func TestIncomingConfigValues(t *testing.T) {
	for _, v := range []string{"true", "false"} {
		got, e := configValue("receiving.require_approval", v)
		if e != nil || got != (v == "true") {
			t.Fatal("missing bool config", v, e)
		}
	}
	if _, e := configValue("receiving.require_approval", "yes"); e == nil {
		t.Fatal("invalid bool accepted")
	}
}
