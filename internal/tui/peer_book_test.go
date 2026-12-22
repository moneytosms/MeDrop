package tui

import (
	"encoding/json"
	tea "github.com/charmbracelet/bubbletea"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPeerBookReviewedFavoriteGroupSetAndStaleRemove(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	state := t.TempDir()
	var writes atomic.Int32
	var scenario atomic.Value
	scenario.Store("favorite")
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			json.NewEncoder(w).Encode([]syncDraftPeer{{Name: "home", Pin: a}, {Name: "work", Pin: b}})
		case "GET /v1/peer-book":
			names := []string{"home"}
			if scenario.Load() == "remove-group" {
				names = append(names, "work")
			}
			json.NewEncoder(w).Encode(bookView{Favorites: []string{}, Groups: map[string][]string{"team": names}})
		case "POST /v1/peer-book":
			writes.Add(1)
			var q struct {
				Action, Peer, Group string
				Pin                 string `json:"target_fingerprint"`
				Peers               []string
				Members             map[string]string `json:"expected_members"`
				Before              struct {
					Present bool
					Members map[string]string
				} `json:"expected_group"`
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil {
				t.Error("malformed payload")
			}
			switch scenario.Load() {
			case "favorite":
				if q.Action != "favorite" || q.Peer != "home" || q.Pin != a {
					t.Errorf("favorite lost pin %+v", q)
				}
				json.NewEncoder(w).Encode(bookView{Favorites: []string{"home"}, Groups: map[string][]string{"team": {"home"}}})
			case "set-group":
				if q.Action != "set-group" || q.Group != "team" || !q.Before.Present || len(q.Before.Members) != 1 || q.Before.Members["home"] != a || len(q.Members) != 2 || q.Members["home"] != a || q.Members["work"] != b || len(q.Peers) != 2 {
					t.Errorf("group lost reviewed identities %+v", q)
				}
				json.NewEncoder(w).Encode(bookView{Favorites: []string{}, Groups: map[string][]string{"team": {"home", "work"}}})
			case "remove-group":
				if q.Action != "remove-group" || q.Group != "team" || !q.Before.Present || len(q.Before.Members) != 2 || q.Before.Members["home"] != a || q.Before.Members["work"] != b || q.Members != nil {
					t.Errorf("remove lacked exact current membership %+v", q)
				}
				http.Error(w, "stale group", 409)
			case "new":
				if q.Action != "set-group" || q.Group != "new" || q.Before.Present || len(q.Before.Members) != 0 || len(q.Members) != 1 || q.Members["home"] != a {
					t.Errorf("new group not guarded %+v", q)
				}
				json.NewEncoder(w).Encode(bookView{Favorites: []string{}, Groups: map[string][]string{"team": {"home"}, "new": {"home"}}})
			}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var m tea.Model = screen{ctx: t.Context(), state: state, title: "Overview", width: 100, height: 32}
	step := func(msg tea.Msg) tea.Cmd { var c tea.Cmd; m, c = m.Update(msg); return c }
	key := func(s string, paste bool) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s), Paste: paste}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	space := tea.KeyMsg{Type: tea.KeySpace}
	start := func() {
		t.Helper()
		cmd := step(key("G", false))
		if cmd == nil {
			t.Fatal("missing peer book")
		}
		step(cmd())
	}
	confirm := func() {
		t.Helper()
		if step(key("y", true)) != nil {
			t.Fatal("paste confirmed")
		}
		cmd := step(key("y", false))
		if cmd == nil || step(key("y", false)) != nil {
			t.Fatal("not exact single confirmation", m.View())
		}
		step(cmd())
	}
	start()
	step(key("f", false))
	if !strings.Contains(m.View(), a) {
		t.Fatal("favorite omitted full pin")
	}
	step(tea.WindowSizeMsg{Width: 20, Height: 5})
	if step(key("y", false)) != nil {
		t.Fatal("tiny view approved favorite")
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 32})
	confirm()
	if writes.Load() != 1 || !strings.Contains(m.View(), "confirmed") {
		t.Fatal(m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	scenario.Store("set-group")
	start()
	step(key("g", false))
	step(enter)
	step(key("j", false))
	step(space)
	step(enter)
	if !strings.Contains(m.View(), a) || !strings.Contains(m.View(), b) || !strings.Contains(m.View(), "Expected current membership") {
		t.Fatal(m.View())
	}
	step(tea.WindowSizeMsg{Width: 50, Height: 12})
	if step(key("y", false)) != nil {
		t.Fatal("unseen membership approved")
	}
	for i := 0; i < 20; i++ {
		step(tea.KeyMsg{Type: tea.KeyPgDown})
	}
	step(tea.WindowSizeMsg{Width: 100, Height: 32})
	confirm()
	if writes.Load() != 2 || !strings.Contains(m.View(), "confirmed") {
		t.Fatal(m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	scenario.Store("remove-group")
	start()
	step(key("g", false))
	step(key("r", false))
	confirm()
	if writes.Load() != 3 || !strings.Contains(m.View(), "not confirmed") || strings.Contains(m.View(), "stale group") {
		t.Fatal(m.View())
	}
	step(tea.KeyMsg{Type: tea.KeyEsc})
	scenario.Store("new")
	start()
	step(key("g", false))
	step(key("a", false))
	step(key("new", true))
	step(enter)
	step(space)
	step(enter)
	if !strings.Contains(m.View(), "Expected group absent") {
		t.Fatal(m.View())
	}
	confirm()
	if writes.Load() != 4 || !strings.Contains(m.View(), "confirmed") {
		t.Fatal(m.View())
	}
}
