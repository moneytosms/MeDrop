package main

import (
	"deviceshare/internal/peerinfo"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNetworksDeviceInfoExplicitOnly(t *testing.T) {
	pin := strings.Repeat("a", 64)
	var probes atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/networks/device-info" {
			if r.Method != http.MethodPost {
				t.Error("not POST")
			}
			probes.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["peer"] != "fixture" || q["target_fingerprint"] != pin {
				t.Error("wrong exact peer")
			}
			_ = json.NewEncoder(w).Encode(peerinfo.Observation{Peer: "fixture", Fingerprint: pin, ObservedAt: time.Now(), SelfReported: true, Info: peerinfo.Local()})
			return
		}
		switch r.URL.Path {
		case "/v1/status":
			_, _ = w.Write([]byte(`{"name":"local","address":"127.0.0.1:1"}`))
		case "/v1/peers", "/v1/networks/reachability":
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"--device-info", "fixture"}, {"--device-info", "fixture", "--fingerprint", "short"}, {"--device-info", "fixture", "--probe", "fixture", "--fingerprint", pin}, {"--discover", "--device-info", "fixture", "--fingerprint", pin}} {
		if err := networks(t.Context(), state, true, args); err == nil {
			t.Fatal("invalid probe flags accepted")
		}
	}
	if probes.Load() != 0 {
		t.Fatal("invalid flags probed")
	}
	if err := networks(t.Context(), state, true, nil); err != nil || probes.Load() != 0 {
		t.Fatal("ordinary report triggered probe")
	}
	if err := networks(t.Context(), state, true, []string{"--device-info", "fixture", "--fingerprint", pin}); err != nil || probes.Load() != 1 {
		t.Fatal("explicit probe absent")
	}
}
