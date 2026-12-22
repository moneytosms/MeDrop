package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
)

func TestOfferClipboardPNGRequiresNativeApprovalAndVerifiesReceipt(t *testing.T) {
	var fixture bytes.Buffer
	if err := png.Encode(&fixture, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	data := fixture.Bytes()
	sum := sha256.Sum256(data)
	path := filepath.Join(t.TempDir(), "synthetic.png")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	pin := strings.Repeat("b", 64)
	id := strings.Repeat("A", 26)
	var called atomic.Int32
	var corrupt atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		var q struct {
			Peer string `json:"peer"`
			Pin  string `json:"target_fingerprint"`
			PNG  []byte `json:"png"`
		}
		d := json.NewDecoder(r.Body)
		d.DisallowUnknownFields()
		if r.Method != http.MethodPost || r.URL.Path != "/v1/clipboard/offer-png" ||
			d.Decode(&q) != nil || q.Peer != "lab" || q.Pin != pin || !bytes.Equal(q.PNG, data) {
			t.Error("offer did not preserve the verified pin and original PNG bytes")
		}
		digest := hex.EncodeToString(sum[:])
		if corrupt.Load() {
			digest = strings.Repeat("0", 64)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"offer_id": id, "expires": time.Now().Add(time.Minute),
			"format": "png", "size": len(data), "digest": digest, "width": 2, "height": 1})
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	invalid := filepath.Join(t.TempDir(), "invalid.png")
	if err := os.WriteFile(invalid, []byte("not a PNG"), 0600); err != nil {
		t.Fatal(err)
	}
	approve := func(string, int64) (bool, error) { return true, nil }
	choose := func() (string, error) { return path, nil }
	if _, err := a.offerClipboardPNG(t.Context(), "lab", "bad pin", func() (string, error) {
		t.Error("invalid pin opened a native picker")
		return path, nil
	}, approve); err == nil {
		t.Fatal("unverified peer was accepted")
	}
	if receipt, err := a.offerClipboardPNG(t.Context(), "lab", pin, func() (string, error) { return "", nil }, func(string, int64) (bool, error) {
		t.Error("picker cancellation asked for confirmation")
		return false, nil
	}); err != nil || receipt != nil {
		t.Fatal("picker cancellation did not end the flow")
	}
	if receipt, err := a.offerClipboardPNG(t.Context(), "lab", pin, choose, func(selected string, size int64) (bool, error) {
		if selected != path || size != int64(len(data)) {
			t.Error("native confirmation did not receive exact file metadata")
		}
		return false, nil
	}); err != nil || receipt != nil {
		t.Fatal("confirmation decline did not end the flow")
	}
	if _, err := a.offerClipboardPNG(t.Context(), "lab", pin, func() (string, error) { return invalid, nil }, approve); err == nil || called.Load() != 0 {
		t.Fatal("unconfirmed or invalid PNG reached the daemon")
	}
	if receipt, err := a.offerClipboardPNG(t.Context(), "lab", pin, choose, approve); err != nil || receipt == nil || receipt.OfferID != id || called.Load() != 1 {
		t.Fatalf("valid offer did not get a verified receipt: %+v %v", receipt, err)
	}
	corrupt.Store(true)
	if receipt, err := a.offerClipboardPNG(t.Context(), "lab", pin, choose, approve); err == nil || receipt != nil || called.Load() != 2 {
		t.Fatal("accepted receipt with mismatched digest")
	}
	if _, err := a.offerClipboardPNG(t.Context(), "lab", pin, choose, func(string, int64) (bool, error) {
		// Change the file after the native metadata preview but before its read.
		return true, os.WriteFile(path, append(data, 0), 0600)
	}); err == nil || called.Load() != 2 {
		t.Fatal("accepted a source changed during confirmation")
	}
	for _, replace := range []bool{false, true} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := a.offerClipboardPNG(t.Context(), "lab", pin, choose, func(string, int64) (bool, error) {
			before, err := os.Stat(path)
			if err != nil {
				return false, err
			}
			if replace {
				if err := os.Rename(path, path+".old"); err != nil {
					return false, err
				}
			}
			// Same valid PNG and mtime for replacement; mutate a same-length
			// byte for the in-place case.
			changed := append([]byte(nil), data...)
			if !replace {
				changed[len(changed)-1] ^= 1
			}
			if err := os.WriteFile(path, changed, 0600); err != nil {
				return false, err
			}
			return true, os.Chtimes(path, before.ModTime(), before.ModTime())
		}); err == nil || called.Load() != 2 {
			t.Fatal("same-size restored-mtime source change reached the daemon")
		}
	}

}
