package client

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func TestManualClipboardPNG(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()
	meta, err := clipboard.DescribePNG(pngBytes, clipboard.MaxPNGBytes)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source, target := filepath.Join(dir, "source.png"), filepath.Join(dir, "copy.png")
	if err := os.WriteFile(source, pngBytes, 0600); err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("d", 64)
	var offers, pulls, condition atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing control authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/peers":
			_ = json.NewEncoder(w).Encode([]map[string]string{{"name": "Peer", "fingerprint": pin}})
			return
		case "POST /v1/clipboard/offer-png":
			offers.Add(1)
		case "POST /v1/clipboard/pull":
			pulls.Add(1)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body struct {
			Peer      string `json:"peer"`
			Pin       string `json:"target_fingerprint"`
			AcceptPNG bool   `json:"accept_png"`
			PNG       []byte `json:"png"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Peer != "Peer" || body.Pin != pin {
			t.Error("expected exact target pin")
			http.Error(w, "incorrect target", 400)
			return
		}
		if r.URL.Path == "/v1/clipboard/offer-png" {
			if body.AcceptPNG || !bytes.Equal(body.PNG, pngBytes) {
				t.Error("unexpected offer contents")
			}
			_ = json.NewEncoder(w).Encode(ClipboardPNGOffer{OfferID: "test-offer", Expires: time.Now().Add(time.Minute), PNGMetadata: meta})
			return
		}
		if !body.AcceptPNG || len(body.PNG) != 0 {
			t.Error("expected explicit PNG pull without payload")
		}
		reported := meta
		switch condition.Load() {
		case 1:
			reported.Digest = strings.Repeat("0", 64)
		case 2:
			_, _ = w.Write([]byte(`{"text":"legacy"}`))
			return
		case 3:
			if err := os.WriteFile(target, []byte("race"), 0600); err != nil {
				t.Error(err)
			}
		}
		_ = json.NewEncoder(w).Encode(struct {
			clipboard.PNGMetadata
			PNG []byte `json:"png"`
		}{reported, pngBytes})
	}))
	defer s.Close()
	for name, body := range map[string]string{"control.addr": strings.TrimPrefix(s.URL, "http://"), "control.token": "test"} {
		if err := os.WriteFile(filepath.Join(state, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	offer, err := OfferClipboardPNG(ctx, state, "Peer", source)
	if err != nil || offer.OfferID != "test-offer" || offer.PNGMetadata != meta {
		t.Fatalf("offer: %+v %v", offer, err)
	}
	if _, err := OfferClipboardPNG(ctx, state, "unpaired", source); err == nil {
		t.Fatal("allowed unpaired alias")
	}
	if err := os.WriteFile(source, []byte("invalid png"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OfferClipboardPNG(ctx, state, "Peer", source); err == nil || offers.Load() != 1 {
		t.Fatal("invalid PNG reached offer endpoint")
	}
	saved, plain, err := PullClipboardPNG(ctx, state, "Peer", target)
	if err != nil || plain != nil || saved.Destination != target || saved.PNGMetadata != meta {
		t.Fatalf("pull: %+v %s %v", saved, plain, err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("saved bytes mismatch: %v", err)
	}
	if _, _, err := PullClipboardPNG(ctx, state, "Peer", target); err == nil || pulls.Load() != 1 {
		t.Fatal("existing file did not stop redemption")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	condition.Store(1)
	if _, _, err := PullClipboardPNG(ctx, state, "Peer", target); err == nil {
		t.Fatal("invalid digest did not stop publication")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("invalid payload left a destination: %v", err)
	}
	condition.Store(2)
	if _, raw, err := PullClipboardPNG(ctx, state, "Peer", target); err != nil || string(raw) != `{"text":"legacy"}` {
		t.Fatalf("legacy fallback: %s %v", raw, err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("text left a destination: %v", err)
	}
	condition.Store(3)
	if _, _, err := PullClipboardPNG(ctx, state, "Peer", target); err == nil {
		t.Fatal("destination collision did not stop publication")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "race" {
		t.Fatalf("collision replaced destination: %q %v", got, err)
	}
	list, err := os.ReadDir(dir)
	if err != nil || len(list) != 2 {
		t.Fatalf("temporary files left: %v %v", list, err)
	}
}
