package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"deviceshare/internal/clipboard"
)

func TestClipboardAcceptPendingExactAndConcurrentDecline(t *testing.T) {
	a, b := startDaemonPair(t)
	cert, err := identity(a.dir)
	if err != nil {
		t.Fatal(err)
	}
	c, transport := (&daemon{cert: cert}).clipboardPeerClient(b.status.Fingerprint)
	defer transport.CloseIdleConnections()
	type response struct {
		clipboardPendingReply
		Text string `json:"text,omitempty"`
		clipboard.Metadata
	}
	call := func(path, generation string) response {
		t.Helper()
		raw := ""
		if path != peerClipboardPendingPath {
			raw = fmt.Sprintf(`{"generation":%q}`, generation)
		}
		req, err := http.NewRequest(http.MethodPost, peerURL(b.status.Address, path), strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var got response
		dec := json.NewDecoder(res.Body)
		dec.DisallowUnknownFields()
		if res.StatusCode != 200 || dec.Decode(&got) != nil {
			t.Fatal("invalid response")
		}
		if got.State != "accepted" && (got.Text != "" || got.Metadata != (clipboard.Metadata{})) {
			t.Fatal("non-accept response leaked clipboard data")
		}
		if got.State != "pending" && got.Generation != "" {
			t.Fatal("read action leaked generation")
		}
		return got
	}
	unknown := func(r response) {
		t.Helper()
		if r.State != "unknown" {
			t.Fatalf("unexpected state: %s", r.State)
		}
	}
	offer := func(format, text string) string {
		t.Helper()
		post(t, b, "/v1/clipboard/offer", map[string]string{"peer": "A", "format": format, "text": text}, 200)
		got := call(peerClipboardPendingPath, "")
		if got.State != "pending" || !validReceivingFingerprint(got.Generation) {
			t.Fatal("offer missing")
		}
		return got.Generation
	}

	stale := offer("text", "stale")
	current := offer("html", "<em>literal</em>")
	unknown(call(peerClipboardAcceptPendingPath, stale))
	if got := call(peerClipboardPendingPath, ""); got.Generation != current {
		t.Fatal("stale acceptance consumed replacement")
	}
	got := call(peerClipboardAcceptPendingPath, current)
	if got.State != "accepted" || got.Format != "html" || got.Text != "<em>literal</em>" || !got.Metadata.Verify(got.Text) {
		t.Fatal("HTML is not exact literal source")
	}
	unknown(call(peerClipboardAcceptPendingPath, current))
	for _, pair := range [][2]string{{"", "legacy literal"}, {"url", "https://example.test/"}} {
		generation := offer(pair[0], pair[1])
		got := call(peerClipboardAcceptPendingPath, generation)
		want := pair[0]
		if want == "" {
			want = "text"
		}
		if got.State != "accepted" || got.Format != want || got.Text != pair[1] || !got.Metadata.Verify(got.Text) {
			t.Fatal("invalid textual acceptance")
		}
	}
	malformed := offer("", "invalid\x00legacy")
	unknown(call(peerClipboardAcceptPendingPath, malformed))
	if got := call(peerClipboardPendingPath, ""); got.Generation != malformed {
		t.Fatal("unsupported payload was consumed")
	}
	generation := offer("text", "race")
	var wg sync.WaitGroup
	start := make(chan struct{})
	out := make(chan string, 2)
	for _, path := range []string{peerClipboardAcceptPendingPath, peerClipboardDeclinePath} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			out <- call(path, generation).State
		}()
	}
	close(start)
	wg.Wait()
	close(out)
	states := map[string]int{}
	for s := range out {
		states[s]++
	}
	if states["unknown"] != 1 || states["accepted"]+states["declined"] != 1 {
		t.Fatalf("expected one winner, got %v", states)
	}
	unknown(call(peerClipboardPendingPath, ""))
}

func TestExactClipboardAcceptRefusesImageFileRefChangedMetadataAndCap(t *testing.T) {
	makeOffer := func() *clipboardOffer {
		meta, err := clipboard.Describe("text", "abcd")
		if err != nil {
			t.Fatal(err)
		}
		return &clipboardOffer{text: "abcd", meta: meta}
	}
	img := makeOffer()
	img.png = []byte{1}
	ref := makeOffer()
	ref.fileRef = &clipboardFileRef{}
	corrupt := makeOffer()
	corrupt.meta.Digest = strings.Repeat("a", 64)
	invalidURL := makeOffer()
	invalidURL.meta.Format = "url"
	for _, o := range []*clipboardOffer{img, ref, corrupt, invalidURL} {
		if _, ok := acceptClipboardOfferText(o, 4); ok {
			t.Fatal("invalid or unsupported offer accepted")
		}
	}
	if _, ok := acceptClipboardOfferText(makeOffer(), 3); ok {
		t.Fatal("live cap not enforced")
	}
}
