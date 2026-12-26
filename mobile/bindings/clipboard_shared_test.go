package bindings

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestSharedClipboardBindings(t *testing.T) {
	t.Setenv("DEVICE_SHARE_IDENTITY_BACKEND", "file")
	computer := Start(t.TempDir(), "127.0.0.1:0", "computer")
	phone := Start(t.TempDir(), "127.0.0.1:0", "phone")
	t.Cleanup(func() { computer.Stop(); phone.Stop() })
	self := func(s *Session) string {
		t.Helper()
		var raw string
		var err error
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if raw, err = s.Call("GET", "status", ""); err == nil {
				return raw
			}
		}
		t.Fatal(err)
		return ""
	}
	a, b := self(computer), self(phone)
	for s, other := range map[*Session]string{computer: b, phone: a} {
		if _, err := s.Call("POST", "peers", other); err != nil {
			t.Fatal(err)
		}
		if view, err := s.SetSharedClipboard(true); err != nil || !strings.Contains(view, `"on":true`) {
			t.Fatal(view, err)
		}
	}
	take := func() (out struct {
		From, Kind, Text string
		Picture          string
	}) {
		t.Helper()
		raw, err := phone.TakeSharedClipboard()
		if err != nil || json.Unmarshal([]byte(raw), &out) != nil {
			t.Fatal(raw, err)
		}
		return out
	}
	if got := take(); got.Kind != "" {
		t.Fatalf("something from nothing: %+v", got)
	}
	if err := computer.ShareClipboardText("from the computer"); err != nil {
		t.Fatal(err)
	}
	if got := take(); got.Text != "from the computer" || got.From != "computer" || got.Kind != "text" {
		t.Fatalf("%+v", got)
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if err := computer.ShareClipboardPicture(picture.Bytes()); err != nil {
		t.Fatal(err)
	}
	if got := take(); got.Kind != "picture" || got.Picture != base64.StdEncoding.EncodeToString(picture.Bytes()) {
		t.Fatalf("%+v", got.Kind)
	}
	if view, err := phone.SharedClipboard(); err != nil || !strings.Contains(view, `"from":"computer"`) {
		t.Fatal(view, err)
	}
	if computer.ShareClipboardText(strings.Repeat("x", 2<<20)) == nil {
		t.Fatal("oversized text accepted")
	}
	if _, err := phone.SetSharedClipboard(false); err != nil {
		t.Fatal(err)
	}
	if got := take(); got.Kind != "" {
		t.Fatalf("off, yet %+v", got)
	}
}
