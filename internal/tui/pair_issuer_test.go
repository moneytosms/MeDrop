package tui

import (
	"bytes"
	"deviceshare/internal/paircard"
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivateIssuerExplicitStartExportStatusCancel(t *testing.T) {
	state := t.TempDir()
	offer := paircard.RemoteOfferCard{Identity: paircard.Card{Name: "local", Address: "10.0.0.1:1234", Fingerprint: strings.Repeat("a", 64)}, ClaimAddress: "10.0.0.1:4321", Code: "23456-ABCDE", ExpiresAt: time.Now().Add(time.Minute).Truncate(time.Second)}
	wire, err := paircard.EncodeRemoteOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("A", 26)
	var starts, status, cancels atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]any
		if r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&q) != nil {
			t.Error("bad control request")
		}
		switch r.URL.Path {
		case "/v1/pair/remote/start":
			starts.Add(1)
			if q["allow_private_listener"] != true || q["ttl_seconds"] != float64(180) {
				t.Error("missing explicit private scope")
			}
			json.NewEncoder(w).Encode(map[string]any{"id": id, "offer_card": wire, "code": offer.Code, "expires_at": offer.ExpiresAt})
		case "/v1/pair/remote/status":
			status.Add(1)
			if q["id"] != id {
				t.Error("wrong status ID")
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "waiting", "expires_at": offer.ExpiresAt})
		case "/v1/pair/remote/cancel":
			cancels.Add(1)
			if q["id"] != id {
				t.Error("wrong cancel ID")
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 80, height: 24}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	if step(key("Y", true)) != nil {
		t.Fatal("paste opened issuer")
	}
	step(key("Y", false))
	if step(key("y", true)) != nil || starts.Load() != 0 {
		t.Fatal("paste started listener")
	}
	step(tea.WindowSizeMsg{Width: 25, Height: 6})
	if step(key("y", false)) != nil {
		t.Fatal("tiny review started listener")
	}
	step(tea.WindowSizeMsg{Width: 80, Height: 24})
	start := step(key("y", false))
	if start == nil {
		t.Fatal("no start")
	}
	step(start())
	if starts.Load() != 1 || strings.Contains(m.View(), offer.Code) || strings.Contains(m.View(), id) {
		t.Fatal("default revealed credential", m.View())
	}
	step(key("v", false))
	if !strings.Contains(m.View(), offer.Code) {
		t.Fatal("explicit reveal missing")
	}
	step(key("v", false))
	if strings.Contains(m.View(), offer.Code) {
		t.Fatal("credential not hidden")
	}
	target := filepath.Join(t.TempDir(), "private.png")
	save := func() {
		t.Helper()
		step(key("e", false))
		step(key(target, true))
		step(tea.KeyMsg{Type: tea.KeyEnter})
		if step(key("y", true)) != nil {
			t.Fatal("paste authorized save")
		}
		cmd := step(key("y", false))
		if cmd == nil {
			t.Fatal("missing explicit QR export", m.View())
		}
		step(cmd())
	}
	save()
	got, err := os.ReadFile(target)
	want, _ := paircard.RemoteOfferPNG(offer)
	if err != nil || !bytes.Equal(got, want) || !strings.Contains(m.View(), "QR saved without overwrite") {
		t.Fatal("wrong saved QR", m.View())
	}
	save()
	got2, _ := os.ReadFile(target)
	if !bytes.Equal(got, got2) || !strings.Contains(m.View(), "QR not saved") {
		t.Fatal("overwrote or falsely confirmed existing QR")
	}
	cmd := step(key("r", false))
	if cmd == nil {
		t.Fatal("status missing")
	}
	step(cmd())
	if status.Load() != 1 || !strings.Contains(m.View(), "Waiting for claim") {
		t.Fatal(m.View())
	}
	step(key("c", false))
	if step(key("y", true)) != nil {
		t.Fatal("paste canceled")
	}
	cmd = step(key("y", false))
	if cmd == nil {
		t.Fatal("explicit cancel missing")
	}
	step(cmd())
	if cancels.Load() != 1 || !strings.Contains(m.View(), "cancelled") || strings.Contains(m.View(), offer.Code) {
		t.Fatal(m.View())
	}
}
func TestPrivateIssuerExpiryClearsCredentials(t *testing.T) {
	m := screen{mode: pairIssuerMode, issuer: issuerDraft{id: "fixture", phase: "reveal", raw: "private URI", offer: paircard.RemoteOfferCard{Code: "SECRET"}}}
	m = m.onIssuerExpired(issuerExpired("fixture"))
	if m.issuer.raw != "" || m.issuer.offer.Code != "" || strings.Contains(m.View(), "SECRET") {
		t.Fatal("expired credential retained")
	}
}
