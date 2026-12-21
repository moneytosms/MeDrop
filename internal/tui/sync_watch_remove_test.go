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

func TestSyncWatchRemovalConfirmsExactSchedule(t *testing.T) {
	for _, scenario := range []string{"removed", "still present", "post failed", "refresh failed"} {
		t.Run(scenario, func(t *testing.T) {
			var posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/sync/watches" || r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("unexpected request outside the authorised watch route")
				}
				if r.Method == http.MethodPost {
					posts.Add(1)
					var body map[string]string
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 ||
						body["action"] != "remove" || body["id"] != "second" {
						t.Error("wrong watch removal target")
					}
					if scenario == "post failed" {
						http.Error(w, "hidden server error", 409)
						return
					}
					fmt.Fprint(w, `{"removed":true}`)
					return
				}
				if r.Method != http.MethodGet {
					t.Error("unexpected watch command")
				}
				if posts.Load() > 0 {
					switch scenario {
					case "refresh failed":
						fmt.Fprint(w, `untrusted data`)
						return
					case "removed", "post failed":
						fmt.Fprint(w, `[{"id":"first"}]`)
						return
					}
				}
				fmt.Fprint(w, `[{"id":"second","peer":"recipient","grant":"docs"},{"id":"first"}]`)
			}))
			defer server.Close()
			state := t.TempDir()
			for name, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			key := func(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }
			origin := screen{ctx: context.Background(), state: state, title: syncReviewTitle, width: 80}
			open, load := origin.Update(key("w"))
			ready, _ := open.Update(load())
			second, _ := ready.Update(key("j"))
			review, action := second.Update(key("D"))
			if action != nil || !strings.Contains(review.View(), "Files already synced stay as they are") {
				t.Fatal("removal without clear review")
			}
			declined, action := review.Update(key("n"))
			if action != nil || declined.(screen).syncPause.pending != "" || posts.Load() != 0 {
				t.Fatal("declining removed the watch")
			}
			if _, again := review.Update(tea.KeyMsg{Type: tea.KeyEnter}); again != nil {
				t.Fatal("Enter confirmed removal")
			}
			busy, apply := review.Update(key("y"))
			if apply == nil {
				t.Fatal("explicit confirmation did not start removal")
			}
			if _, again := busy.Update(key("y")); again != nil {
				t.Fatal("duplicate removal request")
			}
			reply := apply()
			done, _ := busy.Update(reply)
			view := done.View()
			if posts.Load() != 1 || strings.Contains(view, "hidden server error") ||
				strings.Contains(view, "Watch schedule removed.") != (scenario == "removed") {
				t.Fatalf("unexpected removal result: %s", view)
			}
			if scenario != "removed" && !strings.Contains(view, "Could not confirm remove") {
				t.Fatal("ambiguous removal did not tell the user to refresh")
			}
			back, _ := done.Update(tea.KeyMsg{Type: tea.KeyEsc})
			stale, _ := back.Update(reply)
			if stale.(screen).mode == syncPauseMode {
				t.Fatal("late reply reopened the confirmation")
			}
		})
	}
}
