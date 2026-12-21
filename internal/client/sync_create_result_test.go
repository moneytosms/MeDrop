package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func setupCreateResultTestState(t *testing.T, server *httptest.Server) string {
	t.Helper()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestPrepareReviewedCreateResultHeaderIsOptional(t *testing.T) {
	q := ReviewedCreateRequest{Peer: "peer", Pin: strings.Repeat("a", 64), Grant: "docs",
		Revision: strings.Repeat("b", 64), Name: "selected.bin", Digest: strings.Repeat("c", 64)}
	id, writeToken := strings.Repeat("d", 32), strings.Repeat("f", 64)
	for _, test := range []struct {
		name   string
		values []string
		want   string
		bad    bool
	}{
		{"old", nil, "", false},
		{"negotiated", []string{id}, id, false},
		{"duplicate", []string{id, id}, "", true},
		{"uppercase", []string{strings.ToUpper(id)}, "", true},
		{"empty", []string{""}, "", true},
		{"write token not a locator", []string{writeToken}, "", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/v1/sync/prepare-create" || r.URL.RawQuery != "" ||
					r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-Sync-Create-Token") != "" ||
					!slices.Equal(r.Header.Values("X-Sync-Create-Result"), []string{"1"}) {
					t.Error("unexpected prepare request")
				}
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 7 || body["relative_path"] != q.Name {
					t.Error("capability negotiation altered the prepare JSON")
				}
				for _, value := range test.values {
					w.Header().Add("X-Sync-Create-Result-ID", value)
				}
				_ = json.NewEncoder(w).Encode(struct {
					ReviewedCreateRequest
					Token   string    `json:"token"`
					Expires time.Time `json:"expires_at"`
				}{q, writeToken, time.Now().UTC().Add(45 * time.Second)})
			}))
			defer s.Close()
			prepared, err := PrepareReviewedCreate(context.Background(), setupCreateResultTestState(t, s), q)
			if test.bad {
				if prepared != nil || err == nil || strings.Contains(err.Error(), writeToken) {
					t.Fatalf("malformed locator did not fail closed: %v", err)
				}
			} else if err != nil || prepared.ResultID() != test.want {
				t.Fatalf("failed to preserve expected preparation: %v", err)
			}
			if calls.Load() != 1 {
				t.Fatal("unexpected second request")
			}
		})
	}
}

func TestLookupSyncCreateResultUsesOnlyReadOnlyExactContract(t *testing.T) {
	pin, id, secret := strings.Repeat("a", 64), strings.Repeat("b", 32), "private-daemon-text"
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   SyncCreateResultState
		bad    bool
	}{
		{"unknown", 200, `{"state":"unknown"}`, SyncCreateUnknown, false},
		{"confirmed", 200, `{"state":"confirmed_created"}`, SyncCreateConfirmedCreated, false},
		{"missing old daemon", 404, secret, SyncCreateUnknown, true},
		{"non-200", 201, `{"state":"confirmed_created"}`, SyncCreateUnknown, true},
		{"duplicate", 200, `{"state":"unknown","state":"confirmed_created"}`, SyncCreateUnknown, true},
		{"metadata", 200, `{"state":"confirmed_created","name":"` + secret + `"}`, SyncCreateUnknown, true},
		{"unknown spelling", 200, `{"state":"not_created"}`, SyncCreateUnknown, true},
		{"redirect", 307, secret, SyncCreateUnknown, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/v1/sync/create-result" || r.URL.RawQuery != "" ||
					r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("X-Sync-Create-Token") != "" ||
					r.Header.Get("X-Sync-Create-Result") != "" {
					t.Error("not an isolated lookup")
				}
				var q map[string]string
				if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 3 ||
					q["peer"] != "paired" || q["target_fingerprint"] != pin || q["result_id"] != id {
					t.Error("unexpected lookup body")
				}
				w.Header().Set("Location", "/v1/sync/apply-create")
				w.WriteHeader(test.status)
				_, _ = fmt.Fprint(w, test.body)
			}))
			defer s.Close()
			state := setupCreateResultTestState(t, s)
			got, err := LookupSyncCreateResult(context.Background(), state, "paired", pin, id)
			if got != test.want || (err != nil) != test.bad || (err != nil && strings.Contains(err.Error(), secret)) {
				t.Fatalf("result %s %v", got, err)
			}
			if _, err := LookupSyncCreateResult(context.Background(), state, "paired", pin, strings.ToUpper(id)); err == nil {
				t.Fatal("accepted noncanonical locator")
			}
			if calls.Load() != 1 {
				t.Fatal("retried, redirected, or requested invalid input")
			}
		})
	}
}
