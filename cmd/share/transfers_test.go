package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestTransfersFilterAndRedact(t *testing.T) {
	const queue = `[{"id":"queued-1","peer":"desk","status":"queued","kind":"text","text":"SECRET","paths":["/secret/path"],"target_fingerprint":"SECRET_PIN"},
{"id":"active-2","peer":"other","status":"sending","kind":"file","progress":{"phase":"streaming","streamed_bytes":1,"total_bytes":2}},
{"id":"complete-3","peer":"desk","status":"complete","kind":"text","error":"SECRET"}]`
	const inbox = `[{"transfer_key":"inbound","sender":"desk","kind":"text","size":5,"name":"SECRET","path":"/secret/path","digest":"SECRET_DIGEST"}]`
	routes := make(chan string, 20)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routes <- r.Method + " " + r.URL.Path
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing control token")
		}
		if r.Method != "GET" {
			t.Error("listing used a non-GET method")
		}
		switch r.URL.Path {
		case "/v1/queue":
			fmt.Fprint(w, queue)
		case "/v1/inbox":
			fmt.Fprint(w, inbox)
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	state := transferTestState(t, s)
	for _, tc := range []struct {
		args   []string
		ids    []string
		inbox  int
		routes []string
	}{
		{nil, []string{"queued-1", "active-2", "complete-3"}, 1, []string{"GET /v1/queue", "GET /v1/inbox"}},
		{[]string{"list", "--peer", "desk"}, []string{"queued-1", "complete-3"}, 1, []string{"GET /v1/queue", "GET /v1/inbox"}},
		{[]string{"--status", "active", "--peer", "other"}, []string{"active-2"}, 0, []string{"GET /v1/queue"}},
		{[]string{"--status", "completed"}, []string{"complete-3"}, 0, []string{"GET /v1/queue"}},
		{[]string{"--status", "received"}, nil, 1, []string{"GET /v1/inbox"}},
		{[]string{"--status", "failed"}, nil, 0, []string{"GET /v1/queue"}},
	} {
		var out bytes.Buffer
		if err := runTransfers(context.Background(), state, true, tc.args, &out); err != nil {
			t.Fatal(err)
		}
		var got transferOverview
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, item := range got.Queue {
			ids = append(ids, item.ID)
			if item.ID == "active-2" && (item.Progress == nil || item.Progress.StreamedBytes != 1) {
				t.Errorf("progress omitted: %v", item)
			}
		}
		if !slices.Equal(ids, tc.ids) || len(got.Inbox) != tc.inbox || got.Queue == nil || got.Inbox == nil {
			t.Errorf("wrong listing for %v: %s", tc.args, out.String())
		}
		if strings.Contains(out.String(), "SECRET") || strings.Contains(out.String(), "/secret/path") {
			t.Fatal("redacted payload metadata escaped projection")
		}
		for _, want := range tc.routes {
			select {
			case route := <-routes:
				if route != want {
					t.Fatalf("route %q, want %q", route, want)
				}
			default:
				t.Fatalf("missing route %q", want)
			}
		}
	}
	if err := runTransfers(context.Background(), state, true, []string{"--status", "nonsense"}, &bytes.Buffer{}); err == nil {
		t.Fatal("invalid status accepted")
	}
	select {
	case route := <-routes:
		t.Fatalf("unexpected request: %s", route)
	default:
	}
}

func TestTransferActionsRedactQueueReply(t *testing.T) {
	type request struct{ ID, Action, After string }
	requests := make(chan request, 12)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/queue" || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("unexpected control request: %s %s", r.Method, r.URL.Path)
		}
		var req request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		requests <- req
		switch {
		case req.ID == "missing":
			http.NotFound(w, r)
		case req.Action == "discard":
			fmt.Fprint(w, `{"discarded":true}`)
		default:
			fmt.Fprint(w, `{"id":"job","peer":"desk","status":"paused","text":"SECRET","error":"SECRET","paths":["/private"]}`)
		}
	}))
	defer s.Close()
	state := transferTestState(t, s)
	for _, action := range []string{"cancel", "retry", "pause", "resume", "discard", "prioritize", "expire"} {
		args := []string{action, "job"}
		want := request{ID: "job", Action: action}
		if action == "expire" {
			want.After = "never"
			args = append(args, want.After)
		}
		var out bytes.Buffer
		if err := runTransfers(context.Background(), state, true, args, &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "SECRET") || strings.Contains(out.String(), "/private") {
			t.Fatal("action echoed job data")
		}
		select {
		case got := <-requests:
			if got != want {
				t.Errorf("got %v, want %v", got, want)
			}
		default:
			t.Fatal("no action request reached daemon")
		}
	}
	if err := runTransfers(context.Background(), state, true, []string{"pause", "missing"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "404 Not Found") {
		t.Fatalf("expected daemon rejection, got %v", err)
	}
	<-requests
	for _, args := range [][]string{{"pause"}, {"remove", "job"}, {"expire", "job"}, {"cancel", "job", "extra"}, {"discard", ""}} {
		if err := runTransfers(context.Background(), state, true, args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted invalid action %v", args)
		}
	}
	select {
	case got := <-requests:
		t.Fatalf("invalid action reached daemon: %v", got)
	default:
	}
}

func transferTestState(t *testing.T, s *httptest.Server) string {
	t.Helper()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test-token"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return state
}
