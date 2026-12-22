package core

import (
	"bytes"
	"deviceshare/internal/clipboard"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"testing"
)

func TestPairedCheckedRichClipboardExactGenerationAndFormat(t *testing.T) {
	a, b := startDaemonPair(t)
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 3))); e != nil {
		t.Fatal(e)
	}
	payload := buf.Bytes()
	offerPNG := func() {
		post(t, b, "/v1/clipboard/offer-png", map[string]any{"peer": "A", "target_fingerprint": a.status.Fingerprint, "png": payload}, 200)
	}
	offerRef := func() {
		post(t, b, "/v1/clipboard/offer-file-ref", map[string]any{"peer": "A", "target_fingerprint": a.status.Fingerprint, "file_ref": map[string]any{"name": "fixture.txt", "size_bytes": 42}}, 200)
	}
	lookup := func() clipboardPendingReply {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"peer": "B", "target_fingerprint": b.status.Fingerprint})
		c, resp := callControl(a, http.MethodPost, localClipboardPendingPath, raw)
		var o clipboardPendingReply
		if c != 200 || json.Unmarshal(resp, &o) != nil {
			t.Fatal("bad pending state", c)
		}
		return o
	}
	call := func(path, gen string, meta *clipboard.RichPendingMeta) clipboard.RichPendingResponse {
		t.Helper()
		q := richLocalSelection{Peer: "B", Pin: b.status.Fingerprint, RichPendingRequest: clipboard.RichPendingRequest{Generation: gen, Expected: meta}}
		raw, _ := json.Marshal(q)
		c, resp := callControl(a, http.MethodPost, path, raw)
		var o clipboard.RichPendingResponse
		if c != 200 || !clipboard.DecodeRichPending(resp, &o) {
			t.Fatal("bad checked rich response", c)
		}
		return o
	}
	offerPNG()
	old := lookup()
	checked := call(localPendingRichInspect, old.Generation, nil)
	if checked.State != "pending" || checked.Meta == nil || checked.Meta.Width != 2 || checked.Meta.Height != 3 || len(checked.PNG) != 0 {
		t.Fatal("invalid metadata only")
	}
	offerRef()
	current := lookup()
	if current == old || call(localPendingRichAccept, old.Generation, checked.Meta).State != "unknown" || lookup() != current {
		t.Fatal("stale acceptance consumed replacement")
	}
	ref := call(localPendingRichInspect, current.Generation, nil)
	if ref.State != "pending" || ref.Meta == nil || ref.Meta.Name != "fixture.txt" || ref.Meta.SizeBytes != 42 || len(ref.PNG) != 0 {
		t.Fatal("reference inspect")
	}
	if call(localPendingRichAccept, current.Generation, checked.Meta).State != "unknown" || lookup() != current {
		t.Fatal("format mismatch consumed")
	}
	bad := *ref.Meta
	bad.SizeBytes++
	if call(localPendingRichAccept, current.Generation, &bad).State != "unknown" || lookup() != current {
		t.Fatal("metadata mismatch consumed")
	}
	got := call(localPendingRichAccept, current.Generation, ref.Meta)
	if got.State != "accepted" || got.Meta == nil || *got.Meta != *ref.Meta || len(got.PNG) != 0 || lookup().State != "unknown" {
		t.Fatal("exact metadata not accepted")
	}
	if call(localPendingRichAccept, current.Generation, ref.Meta).State != "unknown" {
		t.Fatal("replay succeeded")
	}
	offerPNG()
	current = lookup()
	checked = call(localPendingRichInspect, current.Generation, nil)
	denied := b.status
	denied.Permissions = &Permissions{Text: true}
	post(t, a, "/v1/peers", denied, 200)
	if call(localPendingRichAccept, current.Generation, checked.Meta).State != "unknown" {
		t.Fatal("receiver permission removed but acceptance succeeded")
	}
	allowed := b.status
	allowed.Permissions = &Permissions{Clipboard: true}
	post(t, a, "/v1/peers", allowed, 200)
	if lookup() != current {
		t.Fatal("denied receiver consumed offer")
	}
	got = call(localPendingRichAccept, current.Generation, checked.Meta)
	if got.State != "accepted" || !bytes.Equal(got.PNG, payload) || lookup().State != "unknown" {
		t.Fatal("exact PNG bytes not received")
	}
	post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "text": "not an image"}, 200)
	current = lookup()
	if call(localPendingRichInspect, current.Generation, nil).State != "unknown" || lookup() != current {
		t.Fatal("text accepted by rich-only route")
	}
}
