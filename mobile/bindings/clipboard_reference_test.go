package bindings

import (
	"deviceshare/internal/client"
	"encoding/json"
	"strings"
	"testing"
)

func TestAndroidReferenceOfferAndRequest(t *testing.T) {
	left := Start(t.TempDir(), "127.0.0.1:0", "android")
	defer left.Stop()
	right := Start(t.TempDir(), "127.0.0.1:0", "desktop")
	defer right.Stop()
	l, r := awaitStatus(t, left), awaitStatus(t, right)
	for _, v := range []struct {
		s *Session
		p map[string]string
	}{{left, r}, {right, l}} {
		raw, _ := json.Marshal(map[string]any{"name": v.p["name"], "address": v.p["address"], "fingerprint": v.p["fingerprint"], "permissions": map[string]bool{"clipboard": true, "files": true}})
		if _, e := v.s.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	for _, name := range []string{"/tmp/report.pdf", "../x", "CON.txt", "x\\y", "x\u202ey"} {
		if _, e := InspectFileReference(name, 123); e == nil {
			t.Fatal("unsafe name accepted", name)
		}
	}
	if _, e := left.OfferFileReference("desktop", strings.Repeat("a", 64), "report.pdf", 123); e == nil {
		t.Fatal("bad pin")
	}
	if _, e := left.OfferFileReference("desktop", r["fingerprint"], "report.pdf", 123); e != nil {
		t.Fatal(e)
	}
	review, e := right.PullFileReference("android", l["fingerprint"])
	if e != nil {
		t.Fatal(e)
	}
	meta, _ := client.DescribeClipboardFileRef(client.ClipboardFileRef{Name: "report.pdf", SizeBytes: 123})
	if review.Name() != "report.pdf" || review.AdvertisedSize() != 123 || review.Digest() != meta.Digest || !review.CanRequest() {
		t.Fatal("invalid review")
	}
	notices, e := client.ClipboardRequestNotices(left.ctx, left.state)
	if e != nil || len(notices) != 0 {
		t.Fatal("pull sent a notice", e)
	}
	if e = right.NotifyFileReference(review, "android", l["fingerprint"], strings.Repeat("a", 64)); e == nil {
		t.Fatal("wrong digest")
	}
	if e = right.NotifyFileReference(review, "android", l["fingerprint"], review.Digest()); e != nil {
		t.Fatal(e)
	}
	if e = right.NotifyFileReference(review, "android", l["fingerprint"], review.Digest()); e == nil {
		t.Fatal("review replayed")
	}
	notices, e = client.ClipboardRequestNotices(left.ctx, left.state)
	if e != nil || len(notices) != 1 || notices[0].FileRef.Name != "report.pdf" || notices[0].FileRef.SizeBytes != 123 {
		t.Fatal("notice absent", e)
	}
	queue, e := left.Call("GET", "queue", "")
	if e != nil || strings.Contains(queue, "report.pdf") {
		t.Fatal("notification queued a file", e)
	}
	if _, e = right.PullFileReference("android", l["fingerprint"]); e == nil {
		t.Fatal("offer replayed")
	}
	if _, e = left.OfferClipboardText("desktop", r["fingerprint"], "text", "literal"); e != nil {
		t.Fatal(e)
	}
	review, e = right.PullFileReference("android", l["fingerprint"])
	if e != nil || review.Format() != "text" || review.Text() != "literal" || review.CanRequest() {
		t.Fatal("additive text pull failed", e)
	}
}
