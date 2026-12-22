package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAddressScope(t *testing.T) {
	for endpoint, want := range map[string]string{
		"127.0.0.1:1": "loopback", "[::1]:1": "loopback", "[::ffff:127.0.0.1]:1": "loopback",
		"0.0.0.0:1": "wildcard", "[::]:1": "wildcard", "[fe80::1%eth0]:1": "non-loopback",
		"192.168.1.10:1": "non-loopback", "not-an-ip:1": "unknown", "wrong": "unknown",
	} {
		if got := addressScope(endpoint); got != want {
			t.Errorf("%s: %s, want %s", endpoint, got, want)
		}
	}
}

func TestInspectNetworks(t *testing.T) {
	ctx := context.Background()
	state := t.TempDir()
	offline := InspectNetworks(ctx, state)
	if offline.DaemonReachable || offline.Listener != nil || len(offline.Peers) != 0 || offline.Interfaces == nil || len(offline.Warnings) == 0 {
		t.Fatalf("incorrect offline report: %+v", offline)
	}

	var badPeers atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("expected authenticated read-only control requests")
		}
		switch r.URL.Path {
		case "/v1/status":
			fmt.Fprint(w, `{"name":"Test","address":"127.0.0.1:1234","fingerprint":"public-pin"}`)
		case "/v1/networks/outbound-policy":
			fmt.Fprint(w, `{"active":true,"allow_cidrs":["127.0.0.0/8"],"block_cidrs":[]}`)
		case "/v1/peers":
			if badPeers.Load() {
				http.Error(w, "secret upstream detail", http.StatusInternalServerError)
				return
			}
			fmt.Fprint(w, `[{"name":"Zulu","address":"192.168.1.2:1234","endpoints":["[fd00::2]:1234"]},{"name":"Alpha","address":"127.0.0.1:3456"}]`)
		case "/v1/networks/reachability":
			fmt.Fprint(w, `[]`)
		default:
			t.Errorf("unexpected control route %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s.Close()
	for name, value := range map[string]string{
		"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test-token",
	} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := InspectNetworks(ctx, state)
	if !got.DaemonReachable || got.Listener == nil || got.Listener.Fingerprint != "public-pin" || got.ListenScope != "loopback" ||
		got.NativeOutboundPolicy == nil || !got.NativeOutboundPolicy.Active || len(got.NativeOutboundPolicy.Allow) != 1 || got.NativeOutboundPolicy.Allow[0] != "127.0.0.0/8" || len(got.Peers) != 2 || got.Peers[0].Name != "Alpha" || len(got.Peers[1].Endpoints) != 1 ||
		got.Peers[1].Endpoints[0] != "[fd00::2]:1234" {
		t.Fatalf("incorrect online report: %+v", got)
	}
	badPeers.Store(true)
	got = InspectNetworks(ctx, state)
	if !got.DaemonReachable || len(got.Peers) != 0 || len(got.Warnings) == 0 || strings.Contains(strings.Join(got.Warnings, "\n"), "secret upstream detail") {
		t.Fatalf("incorrect degraded report: %+v", got)
	}
}
