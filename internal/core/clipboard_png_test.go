package core

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"strings"
	"testing"

	"deviceshare/internal/clipboard"
)

func TestManualPNGClipboardOfferRealPeers(t *testing.T) {
	sender, receiver := startDaemonPair(t)
	picture := image.NewRGBA(image.Rect(0, 0, 3, 2))
	picture.Set(1, 1, color.RGBA{R: 240, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, picture); err != nil {
		t.Fatal(err)
	}
	payload := buf.Bytes()
	post := func(d *testDaemon, path string, input any, expected int) []byte {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		code, body := callControl(d, http.MethodPost, path, raw)
		if code != expected {
			t.Fatalf("%s returned %d, want %d (%s)", path, code, expected, body)
		}
		return body
	}
	offer := func(pin string, payload []byte, expected int) []byte {
		return post(sender, "/v1/clipboard/offer-png", map[string]any{
			"peer": "B", "target_fingerprint": pin, "png": payload,
		}, expected)
	}
	pin := receiver.status.Fingerprint
	offer(strings.Repeat("a", 64), payload, 409)
	receipt := offer(pin, payload, 200)
	var meta clipboard.PNGMetadata
	if err := json.Unmarshal(receipt, &meta); err != nil || !clipboard.VerifyPNG(payload, meta, clipboard.MaxPNGBytes) {
		t.Fatal("missing image offer receipt metadata")
	}
	offer(pin, []byte("invalid PNG"), 400) // A rejected replacement leaves the offer intact.
	pull := func(accept bool, expected int) []byte {
		return post(receiver, "/v1/clipboard/pull", map[string]any{"peer": "A", "accept_png": accept}, expected)
	}
	pull(false, 404) // Legacy pulls neither receive nor consume PNG.
	post(receiver, "/v1/config", map[string]any{"clipboard": map[string]int{"max_payload_bytes": 32}}, 200)
	pull(true, 404) // Refusing an image over the receiving cap cannot consume it.
	post(receiver, "/v1/config", map[string]any{"clipboard": map[string]int{"max_payload_bytes": 65536}}, 200)
	body := pull(true, 200)
	var reply clipboardReply
	if err := json.Unmarshal(body, &reply); err != nil || !bytes.Equal(reply.PNG, payload) ||
		reply.Format != meta.Format || reply.Digest != meta.Digest || reply.Width != 3 || reply.Height != 2 {
		t.Fatal("PNG did not survive transport with exact bytes and metadata")
	}
	pull(true, 404)

	offer(pin, payload, 200)
	post(sender, "/v1/config", map[string]any{"clipboard": map[string]int{"max_payload_bytes": 32}}, 200)
	pull(true, 404)
	offer(pin, payload, 400)
}

func TestPulledPNGRequiresOptInAndExactDigest(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	m, err := clipboard.DescribePNG(data, len(data))
	if err != nil {
		t.Fatal(err)
	}
	reply := clipboardReply{PNG: data, Width: m.Width, Height: m.Height, Metadata: clipboard.Metadata{
		Format: "png", Size: m.Size, Digest: m.Digest,
	}}
	if !validPulledClipboard(reply, true, len(data)) || validPulledClipboard(reply, false, len(data)) {
		t.Fatal("receiver opt-in not enforced")
	}
	reply.Digest = strings.Repeat("0", 64)
	if validPulledClipboard(reply, true, len(data)) {
		t.Fatal("invalid PNG digest accepted")
	}
}

func TestPNGRequestLimitMustBeSingleBoundedDecimal(t *testing.T) {
	for _, values := range [][]string{nil, {"0"}, {"-1"}, {"+128"}, {"00128"}, {"8388609"}, {"128", "128"}} {
		r, err := http.NewRequest(http.MethodPost, "https://127.0.0.1/peer/v1/clipboard/pull", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range values {
			r.Header.Add(clipboardPNGHint, value)
		}
		if requestedPNGCap(r) != 0 {
			t.Fatalf("accepted ambiguous or out-of-range limit %v", values)
		}
	}
}
