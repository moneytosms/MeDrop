package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDraftDeliveryUnavailableOnOlderCore(t *testing.T) {
	pin := strings.Repeat("a", 64)
	var statusCalls, deliveryCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Error("wrong method")
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/v1/clipboard/auto":
			statusCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"auto_sync": true, "paused": false, "target_eligible": true, "explicit_text_source": true, "explicit_source_excluded": false, "peer": "fixture", "fingerprint": pin})
		case "/v1/clipboard/auto/receive-source":
			deliveryCalls.Add(1)
			w.WriteHeader(404)
		default:
			t.Error("older core received an unexpected source mutation")
			w.WriteHeader(400)
		}
	}))
	defer srv.Close()
	a := daemonFixture(t, strings.TrimPrefix(srv.URL, "http://"))
	confirmationCalled := false
	if id, err := a.startReviewedDraftDelivery("fixture", pin, func() (bool, error) { confirmationCalled = true; return true, nil }); err == nil || id != "" || confirmationCalled || deliveryCalls.Load() != 1 || a.clip.id != "" {
		t.Fatal("older core silently enabled a delivery mode")
	}
	id, err := a.StartDraftClipboardForwarding("fixture", pin)
	if err != nil || id == "" || a.clip.deliver || statusCalls.Load() != 2 || deliveryCalls.Load() != 1 {
		t.Fatal("ordinary draft source was not independently preserved", err)
	}
}
