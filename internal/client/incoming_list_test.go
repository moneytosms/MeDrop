package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOneBadRequestDoesNotHideTheOthers(t *testing.T) {
	good := func(i int) IncomingNotice {
		id := fmt.Sprintf("%064x", i)
		return IncomingNotice{ID: id, Peer: "Phone (LocalSend)", TransferKey: "localsend-" + id, Name: "a.txt", Kind: "file", ConflictPolicy: "rename", State: "pending", Expires: time.Now().Add(time.Minute)}
	}
	long := good(1000)
	long.Relative = strings.Repeat("x", 1025)
	var reply []any
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(reply) }))
	defer s.Close()
	dir := t.TempDir()
	for name, body := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	list := func() ([]IncomingNotice, error) { return ListIncoming(context.Background(), dir) }

	reply = []any{long, "nonsense", map[string]any{"id": 7}, good(1), good(1), good(2)}
	if rows, err := list(); err != nil || len(rows) != 2 || rows[0].ID != good(1).ID || rows[1].ID != good(2).ID {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	reply = []any{long}
	for i := range 70 {
		reply = append(reply, good(i))
	}
	if rows, err := list(); err != nil || len(rows) != incomingListLimit || rows[0].ID != good(0).ID {
		t.Fatalf("%d rows, %v", len(rows), err)
	}
	reply = []any{long}
	if _, err := list(); err == nil {
		t.Fatal("a list with nothing readable must not look empty")
	}
}
