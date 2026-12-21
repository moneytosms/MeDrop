package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFileRequestCLIRequiresConfirmationAndKeepsTicketPrivate(t *testing.T) {
	ref := `{"name":"notes.txt","size_bytes":42}`
	sum := sha256.Sum256([]byte(ref))
	digest := hex.EncodeToString(sum[:])
	pin, token, id := strings.Repeat("a", 64), strings.Repeat("T", 26), strings.Repeat("I", 26)
	var pulls, notifies, dismissals atomic.Int32
	var variant atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing auth")
		}
		switch r.URL.Path {
		case "/v1/peers":
			fmt.Fprintf(w, `[{"name":"peer","fingerprint":"%s"}]`, pin)
		case "/v1/clipboard/pull":
			var body map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body["peer"] != "peer" || body["target_fingerprint"] != pin || body["accept_file_ref"] != true || body["requestable_file_ref"] != true {
				t.Error("incorrect ticket negotiation")
			}
			pulls.Add(1)
			expires := time.Now().UTC().Add(time.Minute)
			switch variant.Load() {
			case 1:
				fmt.Fprint(w, `{"text":"normal content"}`)
				return
			case 2:
				expires = time.Now().UTC().Add(-time.Second)
			case 3:
				http.Error(w, "secret "+token, 400)
				return
			case 4:
				fmt.Fprintf(w, `{"file_ref":%s,"format":"file-ref","size":%d,"digest":"%s"}`, ref, len(ref), digest)
				return
			}
			fmt.Fprintf(w, `{"file_ref":%s,"format":"file-ref","size":%d,"digest":"%s","file_request":{"token":"%s","expires":"%s"}}`, ref, len(ref), digest, token, expires.Format(time.RFC3339))
		case "/v1/clipboard/file-requests":
			switch r.Method {
			case http.MethodPost:
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 3 || body["peer"] != "peer" || body["target_fingerprint"] != pin || body["token"] != token {
					t.Error("request lost original pin or ticket")
				}
				notifies.Add(1)
				if variant.Load() == 5 {
					http.Error(w, "private "+token, 500)
					return
				}
				fmt.Fprint(w, `{"requested":true}`)
			case http.MethodGet:
				fmt.Fprintf(w, `[{"id":"%s","peer":"peer","file_ref":%s,"expires":"%s","extra_secret":"%s"}]`, id, ref, time.Now().UTC().Add(time.Minute).Format(time.RFC3339), token)
			case http.MethodDelete:
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || body["id"] != id {
					t.Error("dismissal sent the wrong ID")
				}
				dismissals.Add(1)
				fmt.Fprint(w, `{"dismissed":true}`)
			default:
				t.Error("unexpected method")
			}
		default:
			t.Error("unexpected route")
		}
	}))
	defer s.Close()
	state := t.TempDir()
	for name, value := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "fixture"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	req := func(typed bool, interactive bool, line string) (string, error) {
		t.Helper()
		var out bytes.Buffer
		err := clipRequestFile(t.Context(), state, typed, interactive, []string{"peer"}, strings.NewReader(line), &out)
		if strings.Contains(out.String(), token) || err != nil && strings.Contains(err.Error(), token) {
			t.Fatal("request ticket leaked")
		}
		return out.String(), err
	}
	for _, c := range []struct{ typed, interactive bool }{{true, true}, {false, false}} {
		if _, err := req(c.typed, c.interactive, "y\n"); err == nil {
			t.Fatal("unsafe input was accepted")
		}
	}
	if pulls.Load() != 0 {
		t.Fatal("noninteractive request consumed an offer")
	}
	for _, line := range []string{"", "n\n", "y", "yes\n", " y\n", strings.Repeat("y", 128)} {
		got, err := req(false, true, line)
		if err != nil || !strings.Contains(got, "No request sent.") {
			t.Fatalf("unexpected decline: %v %q", err, got)
		}
	}
	for _, v := range []int32{1, 2, 3, 4} {
		variant.Store(v)
		got, err := req(false, true, "y\n")
		if v == 3 && err == nil || v != 3 && err != nil || v == 1 && !strings.Contains(got, "normal content") {
			t.Fatalf("invalid flag fallback: %d %v %q", v, err, got)
		}
	}
	if notifies.Load() != 0 {
		t.Fatal("decline, unavailable ticket or legacy text sent a notice")
	}
	variant.Store(5)
	if _, err := req(false, true, "y\n"); err == nil {
		t.Fatal("ambiguous failure was reported as success")
	}
	variant.Store(0)
	if got, err := req(false, true, "y\n"); err != nil || !strings.Contains(got, "Sender notified. No file sent.") || notifies.Load() != 2 {
		t.Fatalf("unexpected confirmation: %v %q", err, got)
	}
	var out bytes.Buffer
	if err := clipRequests(t.Context(), state, true, []string{"list"}, &out); err != nil || !strings.Contains(out.String(), id) || strings.Contains(out.String(), token) {
		t.Fatalf("bad notice list: %v %q", err, &out)
	}
	if err := clipRequests(t.Context(), state, false, []string{"dismiss", id}, &out); err != nil || dismissals.Load() != 1 {
		t.Fatalf("bad notice dismissal: %v", err)
	}
}
