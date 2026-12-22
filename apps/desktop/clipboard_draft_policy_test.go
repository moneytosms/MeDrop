package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReviewedDraftPolicyNativeReview(t *testing.T) {
	oldPin, newPin, rev := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	for _, tt := range []struct {
		name, action, peer, pin                          string
		excluded, runtimeReady, approve, stale, badReply bool
		want                                             string
		expectConfirm, expectChange                      bool
	}{
		{"cancelled", "enable-target", "New", newPin, false, false, false, false, false, "cancelled", true, false},
		{"enable exact", "enable-target", "New", newPin, false, false, true, false, false, "enabled", true, true},
		{"stale confirmation", "enable-target", "New", newPin, false, false, true, true, false, "", true, true},
		{"unconfirmed response", "enable-target", "New", newPin, false, false, true, false, true, "", true, true},
		{"excluded source", "enable-target", "New", newPin, true, false, true, false, false, "", false, false},
		{"future watcher needs separate consent", "enable-target", "New", newPin, false, true, true, false, false, "", false, false},
		{"wrong pause target", "pause-target", "New", newPin, false, false, true, false, false, "", false, false},
		{"pause exact", "pause-target", "Old", oldPin, false, false, true, false, false, "paused", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var changes atomic.Int32
			runtimeState := "not_implemented"
			if tt.runtimeReady {
				runtimeState = "running"
			}
			status := func(peer, pin, revision string, paused bool) map[string]any {
				return map[string]any{"auto_sync": true, "paused": paused, "target_eligible": true, "explicit_text_source": true, "explicit_source_excluded": tt.excluded, "peer": peer, "fingerprint": pin, "runtime": runtimeState, "runtime_reason": "source_provenance_unavailable", "review_revision": revision}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var q map[string]string
				if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&q) != nil {
					t.Error("unexpected request")
					w.WriteHeader(400)
					return
				}
				switch r.URL.Path {
				case "/v1/clipboard/auto":
					if len(q) != 1 || q["action"] != "status" {
						t.Error("unexpected policy read")
					}
					_ = json.NewEncoder(w).Encode(status("Old", oldPin, rev, false))
				case "/v1/clipboard/auto/reviewed":
					changes.Add(1)
					if len(q) != 4 || q["action"] != tt.action || q["peer"] != tt.peer || q["fingerprint"] != tt.pin || q["review_revision"] != rev {
						t.Error("not exact reviewed policy update")
					}
					if tt.stale {
						http.Error(w, "private detail "+rev, 409)
						return
					}
					gotPeer, gotPin := tt.peer, tt.pin
					if tt.badReply {
						gotPeer, gotPin = "Wrong", oldPin
					}
					_ = json.NewEncoder(w).Encode(status(gotPeer, gotPin, strings.Repeat("d", 64), tt.action == "pause-target"))
				default:
					t.Error("unexpected external operation")
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
			confirmed := false
			receipt, err := a.reviewDraftClipboardPolicy(tt.action, tt.peer, tt.pin, func(review draftPolicyReview) (bool, error) {
				confirmed = true
				if review.CurrentPeer != "Old" || review.CurrentPin != oldPin || review.CurrentMode != "enabled, not paused" || review.RequestedPeer != tt.peer || review.RequestedPin != tt.pin {
					t.Fatal("native review did not use actual previous policy and proposed exact target")
				}
				if msg := review.message(); !strings.Contains(msg, oldPin) || (tt.action == "enable-target" && !strings.Contains(msg, newPin)) || strings.Contains(msg, rev) {
					t.Fatal("native dialog omitted pin or exposed internal revision")
				}
				return tt.approve, nil
			})
			if confirmed != tt.expectConfirm || (changes.Load() != 0) != tt.expectChange || receipt.State != tt.want || (err != nil) != (tt.want == "") {
				t.Fatalf("confirmed=%v changed=%d receipt=%+v error=%v", confirmed, changes.Load(), receipt, err)
			}
			if err != nil && strings.Contains(err.Error(), rev) {
				t.Fatal("daemon revision leaked")
			}
		})
	}
}
