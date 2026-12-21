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

func TestFileReferenceCLIIsMetadataOnly(t *testing.T) {
	const ref = `{"name":"synthetic.txt","size_bytes":99}`
	sum := sha256.Sum256([]byte(ref))
	digest := hex.EncodeToString(sum[:])
	pin := strings.Repeat("a", 64)
	var calls atomic.Int32
	var legacy atomic.Bool
	var mixed atomic.Bool
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("missing loopback auth")
		}
		calls.Add(1)
		switch r.URL.Path {
		case "/v1/peers":
			fmt.Fprintf(w, `[{"name":"peer","fingerprint":"%s"}]`, pin)
		case "/v1/clipboard/offer-file-ref":
			var body struct {
				Peer string          `json:"peer"`
				Pin  string          `json:"target_fingerprint"`
				Ref  json.RawMessage `json:"file_ref"`
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Peer != "peer" || body.Pin != pin || string(body.Ref) != ref {
				t.Errorf("unexpected offer: %+v", body)
			}
			fmt.Fprintf(w, `{"offer_id":"fixture-id","expires":"%s","format":"file-ref","size":%d,"digest":"%s"}`, time.Now().UTC().Add(time.Minute).Format(time.RFC3339), len(ref), digest)
		case "/v1/clipboard/pull":
			var body map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 2 || body["peer"] != "peer" || body["accept_file_ref"] != true {
				t.Errorf("unexpected pull: %v", body)
			}
			if legacy.Load() {
				fmt.Fprint(w, `{"text":"synthetic legacy text"}`)
				return
			}
			if mixed.Load() {
				fmt.Fprint(w, `{"file_ref":`+ref+`,"text":"unexpected"}`)
				return
			}
			fmt.Fprintf(w, `{"file_ref":%s,"format":"file-ref","size":%d,"digest":"%s"}`, ref, len(ref), digest)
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
	var out bytes.Buffer
	for _, args := range [][]string{{"offer-file-ref", "peer", "/path/secret", "99"}, {"offer-file-ref", "peer", "CON", "99"}, {"offer-file-ref", "peer", "synthetic.txt", "+99"}, {"pull", "peer", "--allow-file-ref", "--save", "dest"}} {
		if err := clipFileRef(t.Context(), state, false, args, &out); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input dispatched a request")
	}
	if err := clipFileRef(t.Context(), state, false, []string{"offer-file-ref", "peer", "synthetic.txt", "99"}, &out); err != nil || !strings.Contains(out.String(), "no file sent") {
		t.Fatalf("offer: %v %q", err, &out)
	}
	out.Reset()
	if err := clipFileRef(t.Context(), state, true, []string{"pull", "peer", "--allow-file-ref"}, &out); err != nil || !strings.Contains(out.String(), ref) {
		t.Fatalf("typed pull: %v %q", err, &out)
	}
	out.Reset()
	legacy.Store(true)
	if err := clipFileRef(t.Context(), state, false, []string{"pull", "peer", "--allow-file-ref"}, &out); err != nil || !strings.Contains(out.String(), "synthetic legacy text") {
		t.Fatalf("legacy pull: %v %q", err, &out)
	}
	legacy.Store(false)
	mixed.Store(true)
	out.Reset()
	if err := clipFileRef(t.Context(), state, false, []string{"pull", "peer", "--allow-file-ref"}, &out); err == nil || out.Len() != 0 {
		t.Fatal("malformed reply was accepted")
	}
}
