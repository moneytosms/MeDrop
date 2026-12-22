package tui

import (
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

func TestPairCardPrivateReviewSeparateTrust(t *testing.T) {
	identity := paircard.Card{Name: "laptop", Address: "10.1.2.3:1234", Fingerprint: strings.Repeat("a", 64)}
	offer := paircard.RemoteOfferCard{Identity: identity, ClaimAddress: "10.1.2.3:4321", Code: "23456-ABCDE", ExpiresAt: time.Now().Add(time.Minute).Truncate(time.Second)}
	wire, err := paircard.EncodeRemoteOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	var claims, trusts atomic.Int32
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p map[string]any
		if r.Header.Get("Authorization") != "Bearer fixture" || json.NewDecoder(r.Body).Decode(&p) != nil {
			t.Error("bad control request")
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /v1/pair/remote/redeem":
			claims.Add(1)
			if p["offer_card"] != wire || p["allow_private_connection"] != true {
				t.Error("bad private claim")
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "verify_fingerprints_on_both_devices", "peer": identity})
		case "POST /v1/peers":
			trusts.Add(1)
			if p["fingerprint"] != identity.Fingerprint || p["require_new"] != true {
				t.Error("wrong manual trust")
			}
			w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, width: 80, height: 24, title: "Overview"}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	step(key("K", false))
	step(key(wire, true))
	if strings.Contains(m.View(), wire) || strings.Contains(m.View(), offer.Code) {
		t.Fatal("credential echoed")
	}
	if step(enter) != nil || !strings.Contains(m.View(), identity.Fingerprint) {
		t.Fatal("inspection made a request or lost pin")
	}
	if step(key("y", false)) != nil || step(enter) != nil {
		t.Fatal("inspection authorized action")
	}
	step(key("c", false))
	if step(key("y", true)) != nil {
		t.Fatal("pasted approval")
	}
	step(tea.WindowSizeMsg{Width: 25, Height: 6})
	if step(key("y", false)) != nil {
		t.Fatal("blind claim")
	}
	step(tea.WindowSizeMsg{Width: 80, Height: 24})
	c := step(key("y", false))
	if c == nil || step(key("y", false)) != nil {
		t.Fatal("claim not exact once")
	}
	step(c())
	if claims.Load() != 1 || trusts.Load() != 0 || !strings.Contains(m.View(), "Trust was NOT added") {
		t.Fatal(m.View())
	}
	if step(enter) != nil || m.(screen).trust.phase != trustConfirmPair {
		t.Fatal("manual confirmation unavailable")
	}
	if step(key("y", true)) != nil {
		t.Fatal("pasted trust approval")
	}
	step(tea.WindowSizeMsg{Width: 25, Height: 6})
	if step(key("y", false)) != nil {
		t.Fatal("blind trust")
	}
	step(tea.WindowSizeMsg{Width: 80, Height: 24})
	c = step(key("y", false))
	if c == nil {
		t.Fatal("manual trust missing")
	}
	c()
	if trusts.Load() != 1 {
		t.Fatal("trust not separately confirmed")
	}
}
func TestPairCardV1V2AndCredentialRedaction(t *testing.T) {
	identity := paircard.Card{Name: "laptop", Address: "10.1.2.3:1234", Fingerprint: strings.Repeat("a", 64)}
	v1, err := paircard.Encode(identity)
	if err != nil {
		t.Fatal(err)
	}
	d, ok := inspectTUIpairCard(v1)
	if !ok || d.version != 1 || d.raw != "" {
		t.Fatal("v1 inspection failed")
	}
	offer := paircard.OfferCard{Identity: identity, Code: "23456-ABCDE", ExpiresAt: time.Now().Add(time.Minute).Truncate(time.Second)}
	v2, err := paircard.EncodeOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	d, ok = inspectTUIpairCard(v2)
	if !ok || d.version != 2 || d.raw != "" {
		t.Fatal("v2 retained credential")
	}
	offer.Identity.Name = offer.Code
	v2, err = paircard.EncodeOffer(offer)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok = inspectTUIpairCard(v2); ok {
		t.Fatal("credential-bearing label accepted")
	}
}
func TestTrustReviewCannotApproveUnseenOrPasted(t *testing.T) {
	pin := strings.Repeat("b", 64)
	for _, phase := range []int{trustConfirmPair, trustPermissions, trustConfirmRevoke} {
		v := screen{mode: "trust", width: 28, height: 7, trust: trustEditor{phase: phase, values: [3]string{"peer", "10.1.2.3:1234", pin}, working: trustPeer{Name: "peer", Fingerprint: pin}}}
		action := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}}
		if phase == trustPermissions {
			action = tea.KeyMsg{Type: tea.KeyEnter}
		}
		if _, cmd := v.Update(action); cmd != nil {
			t.Fatal("tiny viewport approved", phase)
		}
		v.width, v.height = 80, 24
		pasted := action
		pasted.Paste = true
		if _, cmd := v.Update(pasted); cmd != nil {
			t.Fatal("pasted approval", phase)
		}
		alt := action
		alt.Alt = true
		if _, cmd := v.Update(alt); cmd != nil {
			t.Fatal("alt approval", phase)
		}
		if !strings.Contains(v.View(), pin) {
			t.Fatal("complete pin missing", phase)
		}
	}
}
