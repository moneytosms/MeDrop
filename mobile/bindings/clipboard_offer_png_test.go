package bindings

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func oversizedClipboardPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, clipboard.MaxPNGDimension+1, 1))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInspectClipboardPNGIsPureAndBounded(t *testing.T) {
	data, meta := clipboardPreviewPNG(t, 2)
	raw, err := InspectClipboardPNG(data)
	var got map[string]any
	if err != nil || json.Unmarshal([]byte(raw), &got) != nil || len(got) != 4 ||
		got["size"] != float64(meta.Size) || got["digest"] != meta.Digest ||
		got["width"] != float64(meta.Width) || got["height"] != float64(meta.Height) {
		t.Fatal("invalid public review metadata", err)
	}
	for _, bad := range [][]byte{nil, []byte("not png"), oversizedClipboardPNG(t), make([]byte, clipboard.MaxPNGBytes+1), append(bytes.Clone(data), 'x')} {
		if raw, err := InspectClipboardPNG(bad); raw != "" || err == nil {
			t.Fatal("out-of-policy image passed review")
		}
	}
}

func TestAndroidClipboardPNGOfferPairedAndExactCancellation(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "left")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "right")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	for s, p := range map[*Session]map[string]string{left: r, right: l} {
		body, _ := json.Marshal(map[string]any{"name": p["name"], "address": p["address"], "fingerprint": p["fingerprint"], "permissions": map[string]bool{"clipboard": true}})
		if _, err := s.Call("POST", "peers", string(body)); err != nil {
			t.Fatal(err)
		}
	}
	data, meta := clipboardPreviewPNG(t, 2)
	offer := func() clipboardPNGReceipt {
		t.Helper()
		raw, err := left.OfferClipboardPNG("right", r["fingerprint"], data)
		var receipt clipboardPNGReceipt
		if err != nil || json.Unmarshal([]byte(raw), &receipt) != nil || receipt.PNGMetadata != meta ||
			receipt.OfferID == "" || time.Until(receipt.Expires) <= 0 {
			t.Fatal("invalid offer receipt", err)
		}
		return receipt
	}
	old := offer()
	replacement := offer()
	if cancelled, err := left.CancelClipboardOffer(old.OfferID); cancelled || err != nil {
		t.Fatal("stale receipt canceled a replacement", err)
	}
	if raw, err := left.OfferClipboardPNG("right", strings.Repeat("a", 64), data); raw != "" || err != errClipboardPNGOffer {
		t.Fatal("offer ignored stale pin")
	}
	got, err := right.PullClipboardPreview("left", l["fingerprint"])
	if err != nil || got == nil || !bytes.Equal(got.PNG(), data) || got.Digest() != meta.Digest {
		t.Fatal("paired pull did not receive the exact replacement PNG", err)
	}
	if cancelled, err := left.CancelClipboardOffer(replacement.OfferID); cancelled || err != nil {
		t.Fatal("consumed offer was reported canceled", err)
	}
	cancel := offer()
	if cancelled, err := left.CancelClipboardOffer(cancel.OfferID); !cancelled || err != nil {
		t.Fatal("pending offer did not cancel", err)
	}
	if _, err := right.PullClipboardPreview("left", l["fingerprint"]); err == nil {
		t.Fatal("canceled PNG was still available")
	}
	large, _ := clipboardPreviewPNG(t, 512)
	if raw, err := left.OfferClipboardPNG("right", r["fingerprint"], large); raw != "" || err != errClipboardPNGOffer {
		t.Fatal("daemon allowed image above its saved cap")
	}
}

func TestAndroidClipboardPNGOfferUsesExactRouteAndRedactsResponse(t *testing.T) {
	data, meta := clipboardPreviewPNG(t, 2)
	pin := strings.Repeat("a", 64)
	valid, err := json.Marshal(clipboardPNGReceipt{OfferID: strings.Repeat("A", 26), Expires: time.Now().Add(30 * time.Second), PNGMetadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	s := fakeClipboardPreviewSession(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]json.RawMessage
		var peer, gotPin string
		var png []byte
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/offer-png" || r.Header.Get("Authorization") != "Bearer synthetic-test-token" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || len(q) != 3 || json.Unmarshal(q["peer"], &peer) != nil || peer != "target" ||
			json.Unmarshal(q["target_fingerprint"], &gotPin) != nil || gotPin != pin || json.Unmarshal(q["png"], &png) != nil || !bytes.Equal(png, data) {
			t.Error("unexpected control request")
		}
		http.Error(w, "must not leak", http.StatusConflict)
	})
	for _, bad := range [][]byte{nil, []byte("not png"), oversizedClipboardPNG(t), make([]byte, clipboard.MaxPNGBytes+1)} {
		if raw, err := s.OfferClipboardPNG("target", pin, bad); raw != "" || err == nil {
			t.Fatal("invalid image escaped validation")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid offer contacted control")
	}
	if raw, err := s.OfferClipboardPNG("target", pin, data); raw != "" || err != errClipboardPNGOffer || calls.Load() != 1 {
		t.Fatal("failed offer leaked daemon response or retried")
	}
	if _, ok := decodeClipboardPNGReceipt(valid, meta, time.Now()); !ok {
		t.Fatal("valid receipt rejected")
	}
	for _, bad := range []string{
		strings.TrimSuffix(string(valid), "}") + `,"offer_id":"` + strings.Repeat("A", 26) + `"}`,
		strings.TrimSuffix(string(valid), "}") + `,"secret":"redact"}`,
		strings.Replace(string(valid), meta.Digest, strings.Repeat("b", 64), 1),
		string(valid) + "{}",
	} {
		if _, ok := decodeClipboardPNGReceipt([]byte(bad), meta, time.Now()); ok {
			t.Fatal("invalid receipt accepted")
		}
	}
}
