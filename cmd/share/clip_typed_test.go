package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/client"
	clipdata "deviceshare/internal/clipboard"
)

func TestTypedClipboardUsesPinnedTargetAndInertInput(t *testing.T) {
	pin := strings.Repeat("d", 64)
	var offered atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			_ = json.NewEncoder(w).Encode([]map[string]string{{"name": "Desk", "fingerprint": pin}})
		case "POST /v1/clipboard/offer":
			offered.Add(1)
			var q map[string]string
			if json.NewDecoder(r.Body).Decode(&q) != nil || q["peer"] != "Desk" || q["target_fingerprint"] != pin || q["format"] != "html" || q["text"] != "<b>fixture</b>" {
				t.Error("wrong typed request")
			}
			meta, _ := clipdata.Describe(q["format"], q["text"])
			_ = json.NewEncoder(w).Encode(client.TypedClipboardOffer{OfferID: "fixture", Expires: time.Now().Add(time.Minute), Metadata: meta})
		default:
			t.Error("unexpected route")
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if err := clipTyped(t.Context(), state, true, []string{"Desk", "--format", "html", "-"}, strings.NewReader("<b>fixture</b>"), &b); err != nil || !json.Valid(b.Bytes()) {
		t.Fatalf("receipt %q %v", b.String(), err)
	}
	for _, pair := range [][2]string{{"url", "file:///tmp/test"}, {"text", "\x00"}, {"png", "fixture"}, {"html", strings.Repeat("a", clipdata.MaxTextBytes+1)}} {
		if err := clipTyped(t.Context(), state, true, []string{"Desk", "--format", pair[0], "-"}, strings.NewReader(pair[1]), &b); err == nil {
			t.Fatal("invalid offer accepted")
		}
	}
	if offered.Load() != 1 {
		t.Fatal("invalid inputs were sent")
	}
}
