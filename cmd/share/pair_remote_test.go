package main

import (
	"bytes"
	"deviceshare/internal/paircard"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemotePairCLIExplicitNetworkAndNoTrust(t *testing.T) {
	calls := make(chan string, 5)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("unexpected control request")
		}
		var p map[string]any
		if json.NewDecoder(r.Body).Decode(&p) != nil {
			t.Error("invalid request")
		}
		switch r.URL.Path {
		case "/v1/pair/remote/start":
			if p["allow_private_listener"] != true || p["ttl_seconds"] != float64(60) {
				t.Error("missing consent or TTL")
			}
		case "/v1/pair/remote/redeem":
			if p["allow_private_connection"] != true || p["offer_card"] == nil {
				t.Error("missing consent or card")
			}
		case "/v1/pair/remote/status", "/v1/pair/remote/cancel":
			if p["id"] != "ABCDEFGHIJKLMNOPQRSTUVWX" {
				t.Error("missing ID")
			}
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		calls <- r.URL.Path
		_, _ = io.WriteString(w, `{}`)
	}))
	defer s.Close()
	state := t.TempDir()
	for k, v := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if e := os.WriteFile(filepath.Join(state, k), []byte(v), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, a := range [][]string{{"start"}, {"redeem", "-"}, {"status", "../peer"}, {"start", "--allow-private", "2"}} {
		if err := runRemotePairCLI(t.Context(), state, true, a, strings.NewReader(""), io.Discard); err == nil {
			t.Fatalf("accepted %v", a)
		}
	}
	if len(calls) != 0 {
		t.Fatal("implicit network request")
	}
	card, err := paircard.EncodeRemoteOffer(paircard.RemoteOfferCard{Identity: paircard.Card{Name: "Fixture", Address: "192.168.1.2:9000", Fingerprint: strings.Repeat("a", 64)}, ClaimAddress: "192.168.1.2:9001", Code: "23456-ABCDE", ExpiresAt: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{{"start", "--allow-private", "60"}, {"redeem", "--allow-private", "-"}, {"status", "ABCDEFGHIJKLMNOPQRSTUVWX"}, {"cancel", "ABCDEFGHIJKLMNOPQRSTUVWX"}} {
		var b bytes.Buffer
		if err := runRemotePairCLI(t.Context(), state, true, a, strings.NewReader(card+"\n"), &b); err != nil || !json.Valid(b.Bytes()) {
			t.Fatalf("%v: %s %v", a, b.String(), err)
		}
		if got := <-calls; got != "/v1/pair/remote/"+a[0] {
			t.Fatalf("incorrect route %s", got)
		}
	}
}
