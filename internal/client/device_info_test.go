package client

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

func TestDeviceInfoClientExactReceipt(t *testing.T) {
	pin := strings.Repeat("a", 64)
	var mode atomic.Int32
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]string
		if r.Method != http.MethodPost || r.URL.Path != "/v1/networks/device-info" || r.Header.Get("Authorization") != "Bearer test" || json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 2 || q["peer"] != "fixture" || q["target_fingerprint"] != pin {
			t.Error("incorrect explicit request")
		}
		v := peerinfo.Observation{Peer: "fixture", Fingerprint: pin, ObservedAt: time.Now(), SelfReported: true, Info: peerinfo.Local()}
		switch mode.Load() {
		case 1:
			v.Fingerprint = strings.Repeat("b", 64)
		case 2:
			v.SelfReported = false
		case 3:
			v.Info.OS = "secret"
		case 4:
			v.ObservedAt = time.Time{}
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ProbePeerDeviceInfo(t.Context(), state, "fixture", "short"); err == nil || calls.Load() != 0 {
		t.Fatal("short pin request")
	}
	for _, m := range []int32{1, 2, 3, 4} {
		mode.Store(m)
		if _, err := ProbePeerDeviceInfo(t.Context(), state, "fixture", pin); err == nil {
			t.Fatal("invalid response accepted")
		}
	}
	mode.Store(0)
	if got, err := ProbePeerDeviceInfo(t.Context(), state, "fixture", pin); err != nil || got.Fingerprint != pin || !got.SelfReported {
		t.Fatal("valid response not accepted")
	}
}
