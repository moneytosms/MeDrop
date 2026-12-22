package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewedFanoutExactPeersAndPartialReceipts(t *testing.T) {
	for _, scenario := range []string{"success", "decline", "cancel picker", "stale before", "stale after", "wrong receipt", "wrong code", "source changed", "duplicate"} {
		t.Run(scenario, func(t *testing.T) {
			left := FanoutPeer{"left", strings.Repeat("a", 64)}
			right := FanoutPeer{"right", strings.Repeat("b", 64)}
			third := FanoutPeer{"third", strings.Repeat("c", 64)}
			selected := []FanoutPeer{third, right, left}
			if scenario == "duplicate" {
				selected = []FanoutPeer{left, {"alias", left.Fingerprint}}
			}
			path := filepath.Join(t.TempDir(), "source.txt")
			if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
				t.Fatal(err)
			}
			gets, posts, picks, confirms := 0, 0, 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					t.Error("missing credentials")
				}
				if r.Method == http.MethodGet && r.URL.Path == "/v1/peers" {
					gets++
					current := []FanoutPeer{left, right, third, {"unselected", strings.Repeat("d", 64)}}
					if scenario == "stale before" || scenario == "stale after" && gets > 1 {
						current[1].Fingerprint = strings.Repeat("e", 64)
					}
					json.NewEncoder(w).Encode(current)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v1/send" {
					t.Error("unexpected request")
					w.WriteHeader(400)
					return
				}
				posts++
				var posted struct {
					Peer   string   `json:"peer"`
					Pin    string   `json:"target_fingerprint"`
					Paths  []string `json:"paths"`
					Review struct {
						Group   string            `json:"group"`
						Members map[string]string `json:"members"`
						AdHoc   bool              `json:"ad_hoc"`
					} `json:"group_review"`
				}
				expected := []FanoutPeer{left, right, third}[posts-1]
				if json.NewDecoder(r.Body).Decode(&posted) != nil || posted.Peer != expected.Name || posted.Pin != expected.Fingerprint || len(posted.Paths) != 1 || posted.Paths[0] != path || !posted.Review.AdHoc || posted.Review.Group != "" || len(posted.Review.Members) != 3 || posted.Review.Members[left.Name] != left.Fingerprint || posted.Review.Members[right.Name] != right.Fingerprint || posted.Review.Members[third.Name] != third.Fingerprint {
					t.Error("lost exact reviewed source or recipients")
				}
				pin := expected.Fingerprint
				if posts == 2 && scenario == "wrong receipt" {
					pin = left.Fingerprint
				}
				if posts == 2 && scenario == "wrong code" {
					w.WriteHeader(200)
				} else {
					w.WriteHeader(202)
				}
				json.NewEncoder(w).Encode(map[string]string{"id": strings.Repeat("f", 64), "peer": expected.Name, "target_fingerprint": pin, "kind": "file", "status": "queued"})
			}))
			defer server.Close()
			a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
			result, err := a.queueReviewedFanout(t.Context(), "file", selected, func() (string, error) {
				picks++
				if scenario == "cancel picker" {
					return "", nil
				}
				return path, nil
			}, func(source string, peers []FanoutPeer) (bool, error) {
				confirms++
				if source != path || len(peers) != 3 || peers[0] != left || peers[1] != right || peers[2] != third {
					t.Fatal("incorrect native review")
				}
				message := fanoutReviewMessage(source, peers)
				for _, p := range peers {
					if !strings.Contains(message, p.Fingerprint) {
						t.Fatal("missing exact reviewed pin")
					}
				}
				if scenario == "source changed" {
					if err := os.WriteFile(path, []byte("changed bytes"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return scenario != "decline", nil
			})
			switch scenario {
			case "success":
				if err != nil || result.State != "queued" || posts != 3 || picks != 1 || confirms != 1 {
					t.Fatalf("success result %+v %v, post=%d", result, err, posts)
				}
				for _, r := range result.Receipts {
					if r.State != "queued" || len(r.ID) != 64 {
						t.Fatal("missing exact receipt")
					}
				}
			case "wrong receipt", "wrong code":
				if err != nil || result.State != "partial" || posts != 2 || len(result.Receipts) != 3 || result.Receipts[0].State != "queued" || result.Receipts[1].State != "unconfirmed" || result.Receipts[2].State != "not_attempted" {
					t.Fatalf("wrong partial result %+v %v", result, err)
				}
			case "duplicate":
				if err == nil || gets != 0 || picks != 0 || posts != 0 {
					t.Fatal("duplicate identity proceeded")
				}
			default:
				if err != nil || posts != 0 || result.State == "queued" {
					t.Fatalf("cancel/stale/source changed got %+v %v posts=%d", result, err, posts)
				}
				if scenario == "stale before" && picks != 0 {
					t.Fatal("stale identity opened picker")
				}
			}
		})
	}
}
