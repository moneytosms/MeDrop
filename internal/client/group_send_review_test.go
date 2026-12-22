package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestReviewedGroupSendStopsAtAmbiguousReceiptAndStalePreflight(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	members := []ReviewedGroupMember{{"first", a}, {"second", b}, {"third", c}}
	state := t.TempDir()
	source := filepath.Join(t.TempDir(), "source.txt")
	if e := os.WriteFile(source, []byte("file"), 0600); e != nil {
		t.Fatal(e)
	}
	var writes atomic.Int32
	var stale atomic.Bool
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peer-book":
			if r.URL.Query().Get("resolve") != "team" {
				t.Error("wrong group")
			}
			v := members
			if stale.Load() {
				v = members[1:]
			}
			json.NewEncoder(w).Encode(v)
		case "POST /v1/send":
			n := writes.Add(1)
			var q struct {
				Peer   string
				Pin    string `json:"target_fingerprint"`
				Paths  []string
				Review struct {
					Group   string
					Members map[string]string
				} `json:"group_review"`
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil || q.Review.Group != "team" || len(q.Review.Members) != 3 || q.Review.Members["third"] != c || len(q.Paths) != 1 || q.Paths[0] != source {
				t.Errorf("invalid guard %+v", q)
			}
			if n == 1 {
				if q.Peer != "first" || q.Pin != a {
					t.Error("wrong first peer")
				}
				w.WriteHeader(202)
				json.NewEncoder(w).Encode(map[string]string{"id": strings.Repeat("d", 64), "peer": "first", "target_fingerprint": a, "kind": "file", "status": "queued"})
			} else if n == 2 {
				if q.Peer != "second" || q.Pin != b {
					t.Error("wrong second peer")
				}
				http.Error(w, "private details", 409)
			} else {
				t.Error("client replayed or continued after uncertainty")
				w.WriteHeader(500)
			}
		default:
			t.Error("unexpected route")
			w.WriteHeader(404)
		}
	}))
	defer h.Close()
	for n, v := range map[string]string{"control.addr": strings.TrimPrefix(h.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, n), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	r := QueueReviewedGroup(t.Context(), state, "team", source, members)
	if r.Preflight != "matched" || len(r.Receipts) != 3 || r.Receipts[0].State != GroupQueueConfirmed || r.Receipts[0].JobID != strings.Repeat("d", 64) || r.Receipts[1].State != GroupQueueUnconfirmed || r.Receipts[2].State != GroupQueueNotAttempted || writes.Load() != 2 {
		t.Fatalf("bad partial result %+v", r)
	}
	stale.Store(true)
	r = QueueReviewedGroup(t.Context(), state, "team", source, members)
	if r.Preflight != "stale" || writes.Load() != 2 {
		t.Fatalf("stale group attempted %+v", r)
	}
	for _, v := range r.Receipts {
		if v.State != GroupQueueNotAttempted {
			t.Fatal("stale receipt marked attempted")
		}
	}
}
