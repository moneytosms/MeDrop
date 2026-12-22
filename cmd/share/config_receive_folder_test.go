package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReviewedReceiveFolder(t *testing.T) {
	const alias = "phone"
	pin := strings.Repeat("ab", 32)
	otherPin := strings.Repeat("cd", 32)
	old := filepath.Join(t.TempDir(), "previous")
	next := filepath.Join(t.TempDir(), "new folder")
	config := func(dir, pin string) string {
		if dir == "" {
			return `{"per_peer":{"neighbor":{"receiving_dir":"untouched"}}}`
		}
		return fmt.Sprintf(`{"per_peer":{"neighbor":{"receiving_dir":"untouched"},"phone":{"receiving_dir":%s,"peer_fingerprint":%s}}}`, jqString(dir), jqString(pin))
	}
	for _, tc := range []struct {
		name, input, previous, desired, savedPin, receipt, outcome string
		machine, interactive, failure, write                       bool
	}{
		{name: "set", input: "y\n", desired: next, receipt: config(next, pin), outcome: "saved for", interactive: true, write: true},
		{name: "clear", input: "y\r\n", previous: old, savedPin: pin, receipt: config("", ""), outcome: "override removed", interactive: true, write: true},
		{name: "decline", input: "n\n", desired: next, outcome: "Nothing was written", interactive: true},
		{name: "EOF is not confirmation", input: "y", desired: next, outcome: "Nothing was written", interactive: true},
		{name: "no change", input: "y\n", previous: next, desired: next, savedPin: pin, outcome: "No change needed", interactive: true},
		{name: "bind legacy folder", input: "y\n", previous: next, desired: next, receipt: config(next, pin), outcome: "Bind this existing folder", interactive: true, write: true},
		{name: "old daemon rejects guards", input: "y\n", desired: next, receipt: "old daemon", interactive: true, failure: true, write: true},
		{name: "not terminal", input: "y\n", desired: next, failure: true},
		{name: "machine mode", input: "y\n", desired: next, machine: true, interactive: true, failure: true},
		{name: "foreign pin", input: "y\n", previous: old, desired: next, savedPin: otherPin, interactive: true, failure: true},
		{name: "relative input", input: "y\n", desired: "relative", interactive: true, failure: true},
		{name: "stale after review", input: "y\n", previous: old, desired: next, interactive: true, failure: true, write: true},
		{name: "wrong receipt pin", input: "y\n", desired: next, receipt: config(next, otherPin), interactive: true, failure: true, write: true},
		{name: "invalid receipt", input: "y\n", desired: next, receipt: `{"per_peer":null}`, interactive: true, failure: true, write: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets, writes atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") == "" {
					t.Error("missing local auth")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/config":
					gets.Add(1)
					fmt.Fprint(w, config(tc.previous, tc.savedPin))
				case "GET /v1/peers":
					gets.Add(1)
					fmt.Fprintf(w, `[{"name":"phone","fingerprint":"%s"}]`, pin)
				case "POST /v1/config":
					writes.Add(1)
					var got map[string]map[string]map[string]string
					want := map[string]map[string]map[string]string{"per_peer": {alias: {
						"receiving_dir": tc.desired, "expected_peer_fingerprint": pin, "expected_receiving_dir": tc.previous,
					}}}
					if json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want) {
						t.Error("wrong or broad configuration update")
					}
					if tc.receipt == "old daemon" {
						http.Error(w, "invalid payload", http.StatusBadRequest)
						return
					}
					if tc.receipt == "" {
						http.Error(w, "private daemon details", http.StatusConflict)
						return
					}
					fmt.Fprint(w, tc.receipt)
				default:
					t.Error("unexpected API call")
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			args := []string{alias, "--clear"}
			if tc.desired != "" {
				args = []string{alias, "--set", tc.desired}
			}
			var out bytes.Buffer
			err := runReviewedReceiveFolder(t.Context(), transferTestState(t, srv), tc.machine, tc.interactive, args, strings.NewReader(tc.input), &out)
			if (err != nil) != tc.failure || tc.outcome != "" && !strings.Contains(out.String(), tc.outcome) ||
				strings.Contains(out.String()+fmt.Sprint(err), "private daemon details") {
				t.Fatalf("unexpected result: %q (%v)", out.String(), err)
			}
			if (writes.Load() == 1) != tc.write || writes.Load() > 1 {
				t.Fatalf("unexpected write count: %d", writes.Load())
			}
			if (!tc.interactive || tc.machine || tc.desired == "relative") && gets.Load() != 0 {
				t.Fatal("rejected command queried daemon")
			}
			if tc.write && !strings.Contains(out.String(), pin) {
				t.Fatal("write did not show exact reviewed pin")
			}
		})
	}
}

func jqString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}
