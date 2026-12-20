package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCall(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/status" || r.Header.Get("Authorization") != "Bearer secret" {
			t.Error("wrong local request")
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"ready":true}`))
	}))
	defer s.Close()
	d := t.TempDir()
	if e := os.WriteFile(filepath.Join(d, "control.addr"), []byte(strings.TrimPrefix(s.URL, "http://")), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(d, "control.token"), []byte("secret"), 0600); e != nil {
		t.Fatal(e)
	}
	b, e := Call(context.Background(), d, "GET", "status", nil)
	if e != nil || string(b) != `{"ready":true}` {
		t.Fatalf("bad response %s: %v", b, e)
	}
	if e := os.WriteFile(filepath.Join(d, "control.addr"), []byte("192.0.2.1:80"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = Call(context.Background(), d, "GET", "status", nil); e == nil {
		t.Fatal("accepted non-loopback")
	}
}
