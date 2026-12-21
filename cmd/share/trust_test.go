package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrustAliasesUseExistingLoopbackAPI(t *testing.T) {
	state := t.TempDir()
	requests := make(chan string, 12)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing daemon control token")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- r.Method + " " + r.URL.Path + " " + string(body)
		if strings.Contains(string(body), `"missing"`) {
			http.Error(w, "unknown paired peer", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	for file, value := range map[string]string{"control.addr": strings.TrimPrefix(server.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, file), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}

	command := func(args ...string) error {
		return run(context.Background(), append([]string{"--json", "--state", state, "trust"}, args...))
	}
	checkRequest := func(want string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("got request %q, want %q", got, want)
			}
		default:
			t.Fatal("no daemon request")
		}
	}
	for _, tc := range []struct {
		args    []string
		request string
	}{
		{[]string{"list"}, "GET /v1/peers "},
		{[]string{"groups"}, "GET /v1/peer-book "},
		{[]string{"favorite", "My phone"}, `POST /v1/peer-book {"action":"favorite","peer":"My phone"}`},
		{[]string{"unfavorite", "My phone"}, `POST /v1/peer-book {"action":"unfavorite","peer":"My phone"}`},
		{[]string{"set-group", "home", "My phone", "laptop"}, `POST /v1/peer-book {"action":"set-group","group":"home","peers":["My phone","laptop"]}`},
		{[]string{"remove-group", "home"}, `POST /v1/peer-book {"action":"remove-group","group":"home"}`},
		{[]string{"revoke", "My phone"}, `POST /v1/revoke {"name":"My phone"}`},
	} {
		if err := command(tc.args...); err != nil {
			t.Fatal(err)
		}
		checkRequest(tc.request)
	}
	if err := command("favorite", "missing"); err == nil || !strings.Contains(err.Error(), "400 Bad Request") {
		t.Fatalf("expected daemon error, got %v", err)
	}
	checkRequest(`POST /v1/peer-book {"action":"favorite","peer":"missing"}`)
	for _, args := range [][]string{{"list", "extra"}, {"revoke"}, {"favorite", "a", "b"}, {"set-group", "home"}, {"pair", "x", "y", "z"}} {
		if err := command(args...); err == nil {
			t.Errorf("accepted malformed or non-trust action %v", args)
		}
	}
	if err := command("--help"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-requests:
		t.Fatalf("invalid arguments or help reached daemon: %q", got)
	default:
	}
}
