package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 255 / max(1, w)), G: 120, B: uint8(y * 255 / max(1, h)), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: 40, G: uint8(x % 256), B: 180, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 20, G: 30, B: 40, A: 255}, color.RGBA{R: 220, G: 210, B: 200, A: 255}}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPictureBindingsAndCache(t *testing.T) {
	imgBytes := makeTestJPEG(t, 64, 48)
	var mu sync.Mutex
	var calls []string
	var putBodies [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		switch r.URL.Path {
		case "/v1/self/name":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["name"] != "Studio Mac" {
				t.Errorf("unexpected name %v", body)
			}
			_, _ = w.Write([]byte(`{}`))
		case "/v1/self/picture-sharing":
			_, _ = w.Write([]byte(`{}`))
		case "/v1/home":
			_, _ = w.Write([]byte(`{"revision":"1","self":{"name":"mac","fingerprint":"abc","picture":"v1","picture_shared":false}}`))
		case "/v1/peers/label":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["label"] != "Pocket" || body["peer"] != "Pixel" || body["fingerprint"] != strings.Repeat("a", 64) {
				t.Errorf("unexpected label body %v", body)
			}
			_, _ = w.Write([]byte(`{}`))
		case "/v1/self/picture":
			if r.Method == http.MethodPut {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				putBodies = append(putBodies, b)
				mu.Unlock()
			}
			_, _ = w.Write([]byte(`{}`))
		case "/v1/peers/picture":
			if r.Method == http.MethodPut {
				b, _ := io.ReadAll(r.Body)
				mu.Lock()
				putBodies = append(putBodies, b)
				mu.Unlock()
			}
			_, _ = w.Write([]byte(`{}`))
		case "/v1/picture":
			if r.URL.Query().Get("fingerprint") == "missing" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if r.URL.Query().Get("fingerprint") == "badtype" {
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte("<script>alert(1)</script>"))
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(imgBytes)
		case "/v1/inbox/dismiss":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["transfer_key"] == "" || body["expected_digest"] == "" {
				t.Errorf("bad dismiss body %v", body)
			}
			_, _ = w.Write([]byte(`{"dismissed":true}`))
		case "/v1/inbox/clear":
			_, _ = w.Write([]byte(`{}`))
		case "/v1/inbox/restore":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["transfer_key"] == "" || body["expected_digest"] == "" {
				t.Errorf("bad restore body %v", body)
			}
			_, _ = w.Write([]byte(`{"restored":true}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))

	dir := t.TempDir()
	picPath := filepath.Join(dir, "pic.jpg")
	if err := os.WriteFile(picPath, imgBytes, 0600); err != nil {
		t.Fatal(err)
	}
	oldDialog := choosePictureDialog
	defer func() { choosePictureDialog = oldDialog }()
	choosePictureDialog = func(_ context.Context, _ string) (string, error) { return picPath, nil }

	pinA := strings.Repeat("a", 64)
	if err := a.SetMyName("Studio Mac"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetWallpaperSharing(false); err != nil {
		t.Fatal(err)
	}
	if err := a.SetLabel("Pixel", pinA, "Pocket"); err != nil {
		t.Fatal(err)
	}
	if err := a.ChooseMyPicture(); err != nil {
		t.Fatal(err)
	}
	if err := a.ResetMyPicture(); err != nil {
		t.Fatal(err)
	}
	if err := a.ChoosePicture("Pixel", pinA); err != nil {
		t.Fatal(err)
	}
	if err := a.ResetPicture("Pixel", pinA); err != nil {
		t.Fatal(err)
	}

	// Picture fetches once per (pin, version) and caches.
	url1, err := a.Picture(pinA, "v1")
	if err != nil || !strings.HasPrefix(url1, "data:image/jpeg;base64,") {
		t.Fatalf("unexpected picture %q err=%v", url1, err)
	}
	url2, err := a.Picture(pinA, "v1")
	if err != nil || url2 != url1 {
		t.Fatalf("cache mismatch")
	}
	// Missing and non-image return empty string with no error.
	if got, err := a.Picture("missing", "v1"); err != nil || got != "" {
		t.Fatalf("expected empty for missing, got %q %v", got, err)
	}
	if got, err := a.Picture("badtype", "v1"); err != nil || got != "" {
		t.Fatalf("expected empty for badtype, got %q %v", got, err)
	}
	if got, err := a.Picture(pinA, ""); err != nil || got != "" {
		t.Fatalf("expected empty for empty version, got %q %v", got, err)
	}

	key1 := strings.Repeat("1", 64) + "-" + strings.Repeat("2", 64) + "-0"
	dig1 := strings.Repeat("3", 64)
	if err := a.DismissReceived([]ReceivedKey{{TransferKey: key1, Digest: dig1}}); err != nil {
		t.Fatal(err)
	}
	if err := a.DismissReceived([]ReceivedKey{{TransferKey: "bad", Digest: dig1}}); err == nil {
		t.Fatal("expected error for invalid dismiss key")
	}
	if err := a.ClearReceived(); err != nil {
		t.Fatal(err)
	}
	if err := a.RestoreReceived([]ReceivedKey{{TransferKey: key1, Digest: dig1}}); err != nil {
		t.Fatal(err)
	}
	if err := a.RestoreReceived([]ReceivedKey{{TransferKey: "bad", Digest: dig1}}); err == nil {
		t.Fatal("expected error for invalid restore key")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(putBodies) != 2 {
		t.Fatalf("expected 2 picture PUTs, got %d", len(putBodies))
	}
	picGets := 0
	for _, c := range calls {
		if strings.HasPrefix(c, "GET /v1/picture?fingerprint="+pinA) {
			picGets++
		}
	}
	if picGets != 1 {
		t.Fatalf("expected 1 cached picture GET, got %d", picGets)
	}
}

func TestThumbnailRestrictions(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "big.png")
	jpgPath := filepath.Join(dir, "pic.jpg")
	gifPath := filepath.Join(dir, "anim.gif")
	txtPath := filepath.Join(dir, "note.txt")
	unlistedPath := filepath.Join(dir, "secret.png")
	linkPath := filepath.Join(dir, "link.png")
	hugePath := filepath.Join(dir, "huge.png")

	if err := os.WriteFile(pngPath, makeTestPNG(t, 400, 200), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jpgPath, makeTestJPEG(t, 100, 300), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gifPath, makeTestGIF(t, 80, 60), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txtPath, []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unlistedPath, makeTestPNG(t, 40, 40), 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(unlistedPath, linkPath)

	// Minimal valid PNG header claiming 10000 x 5000 = 50 megapixels (> 40 MP cap).
	var ihdr bytes.Buffer
	ihdr.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	ihdr.Write([]byte{0, 0, 0, 13, 'I', 'H', 'D', 'R'})
	ihdr.Write([]byte{0, 0, 0x27, 0x10}) // 10000
	ihdr.Write([]byte{0, 0, 0x13, 0x88}) // 5000
	ihdr.Write([]byte{8, 2, 0, 0, 0, 0, 0, 0, 0})
	if err := os.WriteFile(hugePath, ihdr.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"path": pngPath},
			{"path": jpgPath},
			{"path": gifPath},
			{"path": txtPath},
			{"path": linkPath},
			{"path": hugePath},
		})
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))

	for _, tc := range []struct {
		name  string
		path  string
		wantW int
		wantH int
	}{
		{"png landscape", pngPath, 160, 80},
		{"jpg portrait", jpgPath, 53, 160},
		{"gif small", gifPath, 80, 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.Thumbnail(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			const prefix = "data:image/jpeg;base64,"
			if !strings.HasPrefix(got, prefix) {
				t.Fatalf("expected jpeg data url, got %.40q", got)
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(got, prefix))
			if err != nil {
				t.Fatal(err)
			}
			cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil || format != "jpeg" {
				t.Fatalf("decode failed: %v format=%s", err, format)
			}
			if cfg.Width != tc.wantW || cfg.Height != tc.wantH {
				t.Fatalf("got %dx%d, want %dx%d", cfg.Width, cfg.Height, tc.wantW, tc.wantH)
			}
		})
	}

	for _, bad := range []struct {
		name string
		path string
	}{
		{"text", txtPath},
		{"unlisted", unlistedPath},
		{"symlink", linkPath},
		{"over 40mp", hugePath},
		{"missing", filepath.Join(dir, "gone.png")},
	} {
		t.Run(bad.name, func(t *testing.T) {
			got, err := a.Thumbnail(bad.path)
			if err != nil || got != "" {
				t.Fatalf("expected empty without error for %s, got %q err=%v", bad.name, got, err)
			}
		})
	}
}

func TestSyncWallpaperRespectsSharingAndChange(t *testing.T) {
	dir := t.TempDir()
	wp := filepath.Join(dir, "wall.jpg")
	img1 := makeTestJPEG(t, 120, 80)
	if err := os.WriteFile(wp, img1, 0600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	shared := false
	uploads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/home":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"revision": "1",
				"self":     map[string]any{"name": "mac", "fingerprint": "abc", "picture": "v1", "picture_shared": shared},
			})
		case "/v1/self/picture":
			if r.URL.Query().Get("source") != "wallpaper" {
				t.Errorf("expected source=wallpaper, got %s", r.URL.RawQuery)
			}
			_, _ = io.ReadAll(r.Body)
			uploads++
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	oldWP := platformWallpaperPath
	defer func() { platformWallpaperPath = oldWP }()
	platformWallpaperPath = func() string { return wp }

	// Sharing off -> no upload.
	a.syncWallpaperIfNeeded(context.Background(), false)
	mu.Lock()
	if uploads != 0 {
		t.Fatalf("uploaded while sharing off: %d", uploads)
	}
	shared = true
	mu.Unlock()

	// Sharing on -> uploads once; unchanged second sync skips.
	a.syncWallpaperIfNeeded(context.Background(), false)
	a.syncWallpaperIfNeeded(context.Background(), false)
	mu.Lock()
	if uploads != 1 {
		t.Fatalf("expected 1 upload, got %d", uploads)
	}
	mu.Unlock()

	// Modify file time/size -> uploads again.
	img2 := makeTestJPEG(t, 160, 100)
	if err := os.WriteFile(wp, img2, 0600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(wp, future, future)
	a.syncWallpaperIfNeeded(context.Background(), false)
	mu.Lock()
	if uploads != 2 {
		t.Fatalf("expected 2 uploads after change, got %d", uploads)
	}
	mu.Unlock()

	// Folder path -> silently ignored.
	platformWallpaperPath = func() string { return dir }
	a.syncWallpaperIfNeeded(context.Background(), false)
	mu.Lock()
	if uploads != 2 {
		t.Fatalf("uploaded directory: %d", uploads)
	}
	mu.Unlock()
}
