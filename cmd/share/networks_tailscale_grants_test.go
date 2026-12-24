package main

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

func TestNetworksTailscaleExplicitGrantAndSource(t *testing.T) {
	pin := strings.Repeat("a", 64)
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		switch r.URL.Path {
		case "/v1/discovery/tailscale-grants":
			if r.Method == "POST" {
				var q struct {
					Peer, Fingerprint string
					Enabled           *bool
				}
				if json.NewDecoder(r.Body).Decode(&q) != nil || q.Peer != "Phone" || q.Fingerprint != pin || q.Enabled == nil {
					t.Error("invalid grant selection")
				}
			}
		case "/v1/discovery/tailscale-from-peer":
			var q map[string]string
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || q["peer"] != "Desktop" || q["target_fingerprint"] != pin {
				t.Error("invalid source selection")
			}
		default:
			t.Error("unexpected endpoint", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, args := range [][]string{{"--tailscale-share", "Phone"}, {"--tailscale-grants", "--fingerprint", pin}, {"--tailscale-share", "Phone", "--tailscale-from", "Desktop", "--fingerprint", pin}} {
		if e := networks(t.Context(), state, true, args); e == nil {
			t.Fatal("accepted invalid mode")
		}
	}
	if n.Load() != 0 {
		t.Fatal("invalid action reached control")
	}
	for _, args := range [][]string{{"--tailscale-share", "Phone", "--fingerprint", pin}, {"--tailscale-unshare", "Phone", "--fingerprint", pin}, {"--tailscale-grants"}, {"--tailscale-from", "Desktop", "--fingerprint", pin}} {
		if e := networks(t.Context(), state, true, args); e != nil {
			t.Fatal(e)
		}
	}
	if n.Load() != 4 {
		t.Fatal("missing local requests", n.Load())
	}
}
