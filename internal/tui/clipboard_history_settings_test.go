package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestHistorySettingChangesOnlyAfterExplicitReview(t *testing.T) {
	for _, initial := range []bool{false, true} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			var on atomic.Bool
			on.Store(initial)
			var posts, gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer fixture" || r.URL.Path != "/v1/config" {
					t.Errorf("unexpected route: %s", r.URL.Path)
				}
				switch r.Method {
				case http.MethodPost:
					posts.Add(1)
					var b map[string]map[string]bool
					if json.NewDecoder(r.Body).Decode(&b) != nil || len(b) != 1 || len(b["clipboard"]) != 1 || b["clipboard"]["history_enabled"] == initial {
						t.Error("history change was not a narrow boolean patch")
					}
					on.Store(!initial)
				case http.MethodGet:
					gets.Add(1)
				default:
					t.Error("unexpected method")
				}
				fmt.Fprintf(w, `{"clipboard":{"history_enabled":%t,"auto_sync":true},"receiving":{"default_dir":"private fixture"}}`, on.Load())
			}))
			defer server.Close()
			state := t.TempDir()
			for n, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); err != nil {
					t.Fatal(err)
				}
			}
			key := func(x string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(x)} }
			root := screen{ctx: context.Background(), state: state, title: clipboardHistoryTitle, width: 90, height: 22}
			start, load := root.Update(key("o"))
			if load == nil {
				t.Fatal("history prompt did not load")
			}
			review, _ := start.Update(load())
			if posts.Load() != 0 || gets.Load() != 1 || !strings.Contains(review.View(), "Clipboard history is o") || strings.Contains(review.View(), "private fixture") {
				t.Fatal("review was not read-only or exposed other config")
			}
			narrow, _ := review.Update(tea.WindowSizeMsg{Width: 22, Height: 6})
			if _, goAhead := narrow.Update(key("y")); goAhead != nil {
				t.Fatal("truncated review allowed a write")
			}
			cancelled, _ := review.Update(key("n"))
			if cancelled.(screen).mode == clipboardHistorySettingMode || posts.Load() != 0 {
				t.Fatal("decline wrote settings")
			}
			if _, yes := review.Update(tea.KeyMsg{Type: tea.KeyEnter}); yes != nil {
				t.Fatal("generic Enter confirmed a write")
			}
			working, save := review.Update(key("y"))
			if _, again := working.Update(key("y")); again != nil || save == nil {
				t.Fatal("single explicit write guard failed")
			}
			done, _ := working.Update(save())
			if posts.Load() != 1 || gets.Load() != 2 || on.Load() == initial || !strings.Contains(done.View(), "is now") {
				t.Fatalf("unconfirmed setting transition: %s", done.View())
			}
		})
	}
}
