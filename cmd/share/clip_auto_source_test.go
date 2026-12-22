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
)

type sourceReadSpy struct {
	t        *testing.T
	calls    int
	value    string
	prepared *atomic.Bool
}

func (s *sourceReadSpy) Read(p []byte) (int, error) {
	s.calls++
	if !s.prepared.Load() {
		s.t.Error("read source before preparation")
	}
	return copy(p, s.value), io.EOF
}

func TestClipAutoSourcePreparationAndReceipt(t *testing.T) {
	pin, token := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, scenario := range []struct {
		name             string
		prepareOK        bool
		input            string
		state            string
		malformedReceipt bool
		wantCalls        int
		wantRead         bool
		wantErr          bool
	}{
		{"success", true, "literal source\n", "offered", false, 3, true, false},
		{"skipped", true, "secret fixture", "skipped", false, 3, true, false},
		{"prepare failure", false, "never read", "", false, 1, false, true},
		{"oversize", true, strings.Repeat("x", 65), "", false, 2, true, true},
		{"invalid UTF8", true, string([]byte{0xff}), "", false, 2, true, true},
		{"untrusted receipt", true, "not echoed", "offered", true, 3, true, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var prepared atomic.Bool
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var q map[string]string
				if r.URL.Path != "/v1/clipboard/auto/source" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&q) != nil {
					t.Error("unexpected source request")
					w.WriteHeader(400)
					return
				}
				switch q["action"] {
				case "prepare":
					if len(q) != 3 || q["peer"] != "Desk" || q["fingerprint"] != pin {
						t.Error("not exact peer preparation")
					}
					if !scenario.prepareOK {
						http.Error(w, "private failure "+token, 409)
						return
					}
					prepared.Store(true)
					_ = json.NewEncoder(w).Encode(map[string]any{"state": "ready", "ticket": token, "max_bytes": 64, "expires": time.Now().Add(30 * time.Second)})
				case "offer":
					if len(q) != 3 || q["ticket"] != token || q["text"] != scenario.input {
						t.Error("wrong explicit literal input")
					}
					if scenario.malformedReceipt {
						_ = json.NewEncoder(w).Encode(map[string]any{"state": "offered", "offer_id": token, "text": scenario.input, "expires": time.Now().Add(time.Minute)})
						return
					}
					if scenario.state == "offered" {
						_ = json.NewEncoder(w).Encode(map[string]any{"state": "offered", "offer_id": strings.Repeat("C", 26), "expires": time.Now().Add(time.Minute)})
					} else {
						_ = json.NewEncoder(w).Encode(map[string]string{"state": "skipped"})
					}
				case "discard":
					if len(q) != 2 || q["ticket"] != token {
						t.Error("discarded different ticket")
					}
					_, _ = io.WriteString(w, `{"state":"discarded"}`)
				default:
					t.Error("unexpected action")
					w.WriteHeader(400)
				}
			}))
			defer s.Close()
			state := t.TempDir()
			for n, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
					t.Fatal(err)
				}
			}
			reader := sourceReadSpy{t: t, value: scenario.input, prepared: &prepared}
			var out bytes.Buffer
			err := runClipAutoSource(t.Context(), state, []string{"offer-source", "Desk", strings.ToUpper(pin), "-"}, &reader, &out)
			if (err != nil) != scenario.wantErr || int(calls.Load()) != scenario.wantCalls || (reader.calls > 0) != scenario.wantRead {
				t.Fatalf("calls=%d read=%d err=%v", calls.Load(), reader.calls, err)
			}
			if strings.Contains(out.String(), token) || strings.Contains(out.String(), scenario.input) || (err != nil && strings.Contains(err.Error(), token)) {
				t.Fatal("explicit source data or ticket leaked")
			}
			if err == nil && !strings.Contains(out.String(), scenario.state) {
				t.Fatal("status missing")
			}
		})
	}
}
