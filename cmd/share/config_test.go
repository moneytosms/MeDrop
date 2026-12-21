package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigLoopbackContract(t *testing.T) {
	const fixture = `{"receiving":{"conflict_policy":"rename","preserve_times":false},"clipboard":{"history_enabled":false}}`
	requests := make(chan string, 10)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/config" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected target %s", r.URL.Path)
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- r.Method + " " + string(b)
		if strings.Contains(string(b), `"history_limit":999`) {
			http.Error(w, "history limit out of range", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, fixture)
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		args            []string
		request, output string
	}{
		{[]string{"show"}, "GET ", fixture},
		{[]string{"get", "clipboard.history_enabled"}, "GET ", "false"},
		{[]string{"set", "receiving.preserve_times=false", "clipboard.excluded_apps=[]"}, `POST {"clipboard":{"excluded_apps":[]},"receiving":{"preserve_times":false}}`, fixture},
		{[]string{"set", "--peer", "My phone", "receiving_dir="}, `POST {"per_peer":{"My phone":{"receiving_dir":""}}}`, fixture},
	} {
		var out bytes.Buffer
		if err := runConfig(context.Background(), state, true, c.args, &out); err != nil {
			t.Fatal(err)
		}
		select {
		case got := <-requests:
			if got != c.request {
				t.Errorf("request %q, want %q", got, c.request)
			}
		default:
			t.Fatal("no daemon request")
		}
		if got := out.String(); got != c.output+"\n" {
			t.Errorf("output %q, want %q", got, c.output)
		}
	}
	for _, args := range [][]string{
		{"set", "receiving.preserve_times=maybe"},
		{"set", "receiving.default_dir=relative"},
		{"set", "receiving.conflict_policy=unknown"},
		{"set", "receiving.unrecognized=1"},
		{"set", "clipboard.paused=true", "clipboard.paused=false"},
		{"set", "clipboard.excluded_apps=null"},
		{"set", "--peer", "My phone", "receiving_dir=relative"},
	} {
		if err := runConfig(context.Background(), state, true, args, io.Discard); err == nil {
			t.Errorf("accepted invalid arguments: %v", args)
		}
	}
	select {
	case got := <-requests:
		t.Fatalf("invalid arguments reached daemon: %q", got)
	default:
	}
	var out bytes.Buffer
	err := runConfig(context.Background(), state, true, []string{"set", "clipboard.history_limit=999"}, &out)
	if err == nil || !strings.Contains(err.Error(), "history limit out of range") || out.Len() != 0 {
		t.Fatalf("expected daemon validation error and empty stdout, got %v %q", err, out.String())
	}
}
