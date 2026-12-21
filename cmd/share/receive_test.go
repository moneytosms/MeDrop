package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestReceiveCommandRouting(t *testing.T) {
	for _, tc := range []struct{ in, out []string }{
		{nil, []string{"inbox"}},
		{[]string{"inbox"}, []string{"inbox"}},
		{[]string{"read", "key"}, []string{"inbox", "read", "key"}},
		{[]string{"save", "key", "dest"}, []string{"inbox", "save", "key", "dest"}},
		{[]string{"accept", "peer"}, []string{"clip", "pull", "peer"}},
		{[]string{"accept", "peer", "--save-png", "out"}, []string{"clip", "pull", "peer", "--save-png", "out"}},
	} {
		got, err := receiveCommand(tc.in)
		if err != nil || !reflect.DeepEqual(got, tc.out) {
			t.Fatalf("%v produced %v %v", tc.in, got, err)
		}
	}
	for _, args := range [][]string{{"read"}, {"save", "key"}, {"accept", "peer", "--copy"}, {"accept", "peer", "--save-png"}, {"inbox", "extra"}} {
		if _, err := receiveCommand(args); err == nil {
			t.Fatalf("accepted invalid arguments: %v", args)
		}
	}
}
func TestReceiveLoopbackNoImplicitAcceptance(t *testing.T) {
	calls := make(chan string, 3)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls <- r.Method + " " + r.URL.Path
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/inbox":
			_, _ = io.WriteString(w, `[]`)
		case "POST /v1/clipboard/pull":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["peer"] != "desk" {
				t.Error("unexpected pull request")
			}
			_, _ = io.WriteString(w, `{"text":"fixture"}`)
		default:
			t.Error("unexpected route")
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"receive"}, {"receive", "accept", "desk"}} {
		if err := run(t.Context(), append([]string{"--json", "--state", state}, args...)); err != nil {
			t.Fatal(err)
		}
	}
	if len(calls) != 2 || <-calls != "GET /v1/inbox" || <-calls != "POST /v1/clipboard/pull" {
		t.Fatal("receive list issued unexpected writes")
	}
}
