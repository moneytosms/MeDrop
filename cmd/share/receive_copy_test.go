package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	clipmeta "deviceshare/internal/clipboard"
)

func TestReceiveExplicitCopyPinsAndValidatesBeforeWriting(t *testing.T) {
	pin := strings.Repeat("a", 64)
	const fixture = "<b>fixed synthetic clipboard fixture</b>"
	const safeStatus = "Clipboard writer accepted the received text.\n"
	for _, tc := range []struct {
		name, wantErr                    string
		preflightErr, writerErr, invalid bool
		machine                          bool
		wantCalls, wantWrites            int32
	}{
		{name: "literal-html", wantCalls: 2, wantWrites: 1},
		{name: "writer-error", writerErr: true, wantErr: "already pulled", wantCalls: 2, wantWrites: 1},
		{name: "unsupported", invalid: true, wantErr: "may have been consumed", wantCalls: 2},
		{name: "preflight-failure", preflightErr: true, wantErr: "writer unavailable"},
		{name: "machine-output-refused", machine: true, wantErr: "does not accept --json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls, writes atomic.Int32
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Error("missing authenticated local control")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/peers":
					_ = json.NewEncoder(w).Encode([]map[string]string{{"name": "desk", "fingerprint": pin}})
				case "POST /v1/clipboard/pull":
					var body map[string]string
					want := map[string]string{"peer": "desk", "target_fingerprint": pin}
					if json.NewDecoder(r.Body).Decode(&body) != nil || !reflect.DeepEqual(body, want) {
						t.Error("pull not limited to the exact pinned pair")
					}
					meta, _ := clipmeta.Describe("html", fixture)
					if tc.invalid {
						meta.Digest = "mismatch"
					}
					_ = json.NewEncoder(w).Encode(struct {
						Text string `json:"text"`
						clipmeta.Metadata
					}{fixture, meta})
				default:
					t.Error("unexpected local API operation")
					w.WriteHeader(404)
				}
			}))
			defer s.Close()
			dir := t.TempDir()
			for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
				if err := os.WriteFile(filepath.Join(dir, k), []byte(v), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			err := copyReceivedText(t.Context(), dir, tc.machine, "desk", &out, func() (receiveClipboardWriter, error) {
				if calls.Load() != 0 || tc.machine {
					t.Error("preflight ran after the pull or for JSON")
				}
				if tc.preflightErr {
					return nil, errors.New("writer unavailable")
				}
				return func(ctx context.Context, s string) error {
					writes.Add(1)
					if s != fixture || calls.Load() != 2 {
						t.Error("writer received unverified or altered text")
					}
					if _, ok := ctx.Deadline(); !ok {
						t.Error("writer had no bound")
					}
					if tc.writerErr {
						return errors.New(fixture)
					}
					return nil
				}, nil
			})
			if tc.wantErr == "" {
				if err != nil || out.String() != safeStatus {
					t.Fatalf("copy status: %v; %q", err, out.String())
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(err.Error(), fixture) || out.Len() != 0 {
				t.Error("misleading or unsanitized failure")
			}
			if calls.Load() != tc.wantCalls || writes.Load() != tc.wantWrites {
				t.Fatalf("calls=%d writes=%d; want calls=%d writes=%d", calls.Load(), writes.Load(), tc.wantCalls, tc.wantWrites)
			}
		})
	}
}
