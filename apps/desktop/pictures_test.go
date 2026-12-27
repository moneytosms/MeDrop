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
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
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

func TestVideoThumbnailRestrictions(t *testing.T) {
	dir := t.TempDir()
	stateDir := t.TempDir()
	inboxDir := filepath.Join(stateDir, "inbox")
	if err := os.MkdirAll(inboxDir, 0700); err != nil {
		t.Fatal(err)
	}
	mp4Path := filepath.Join(dir, "clip.mp4")
	movPath := filepath.Join(dir, "clip.MOV")
	relPath := "inbox/clip.webm"
	absRelPath := filepath.Join(stateDir, "inbox", "clip.webm")
	aviPath := filepath.Join(dir, "clip.avi")
	unlistedPath := filepath.Join(dir, "secret.mp4")
	linkPath := filepath.Join(dir, "link.mp4")
	for _, p := range []string{mp4Path, movPath, absRelPath, aviPath, unlistedPath} {
		if err := os.WriteFile(p, []byte("fake video"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(unlistedPath, linkPath)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"path": mp4Path},
			{"path": movPath},
			{"path": relPath},
			{"path": aviPath},
			{"path": linkPath},
		})
	}))
	defer server.Close()
	a := daemonFixture(t, strings.TrimPrefix(server.URL, "http://"))
	if err := os.Rename(inboxDir, filepath.Join(a.state, "inbox")); err != nil {
		t.Fatal(err)
	}
	absRelPath = filepath.Join(a.state, "inbox", "clip.webm")

	pngBytes := makeTestPNG(t, 320, 160)
	var mu sync.Mutex
	var seen []string
	oldFn := platformVideoThumbnail
	defer func() { platformVideoThumbnail = oldFn }()
	platformVideoThumbnail = func(_ context.Context, path, ext string, _ os.FileInfo) ([]byte, error) {
		mu.Lock()
		seen = append(seen, path+"|"+ext)
		mu.Unlock()
		return pngBytes, nil
	}

	for _, okPath := range []string{mp4Path, movPath, relPath} {
		got, err := a.Thumbnail(okPath)
		if err != nil {
			t.Fatal(err)
		}
		const prefix = "data:image/jpeg;base64,"
		if !strings.HasPrefix(got, prefix) {
			t.Fatalf("%s: expected jpeg data url, got %.40q", okPath, got)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(got, prefix))
		if err != nil {
			t.Fatal(err)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || format != "jpeg" || cfg.Width != 160 || cfg.Height != 80 {
			t.Fatalf("%s: got %dx%d %s err=%v", okPath, cfg.Width, cfg.Height, format, err)
		}
	}
	for _, bad := range []string{aviPath, unlistedPath, linkPath, filepath.Join(dir, "gone.mp4")} {
		if got, err := a.Thumbnail(bad); err != nil || got != "" {
			t.Fatalf("%s: expected empty, got %q err=%v", bad, got, err)
		}
	}
	mu.Lock()
	if len(seen) != 3 {
		t.Fatalf("expected 3 video thumbnail calls, got %v", seen)
	}
	if seen[2] != absRelPath+"|.webm" {
		t.Fatalf("unexpected relative resolution: %q", seen[2])
	}
	mu.Unlock()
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

// TestLiveHomePicturesAndInbox verifies desktop Go bindings against two real
// isolated engines built from this checkout. Run with DEVICE_SHARE_TEST_DAEMON.
func TestLiveHomePicturesAndInbox(t *testing.T) {
	daemon := os.Getenv("DEVICE_SHARE_TEST_DAEMON")
	if daemon == "" {
		t.Skip("provide DEVICE_SHARE_TEST_DAEMON to run the two-engine picture check")
	}
	t.Setenv("DEVICE_SHARE_IDENTITY_BACKEND", "file")
	start := func(name string) *App {
		t.Helper()
		state := filepath.Join(t.TempDir(), "state")
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		cmd := exec.Command(daemon, "--state", state, "--listen", addr, "--name", name)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		a := &App{state: state}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := a.Snapshot(); err == nil {
				return a
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("daemon did not start: %s", name)
		return nil
	}
	left, right := start("left"), start("right")
	type homeResp struct {
		Self struct {
			Name          string `json:"name"`
			Fingerprint   string `json:"fingerprint"`
			Picture       string `json:"picture"`
			PictureShared bool   `json:"picture_shared"`
		} `json:"self"`
		People []struct {
			Name        string `json:"name"`
			Label       string `json:"label"`
			Fingerprint string `json:"fingerprint"`
			Picture     string `json:"picture"`
		} `json:"people"`
		Received []struct {
			TransferKey string `json:"transfer_key"`
			Digest      string `json:"digest"`
			Path        string `json:"path"`
		} `json:"received"`
	}
	readHome := func(a *App) homeResp {
		t.Helper()
		raw, err := a.Home("", false)
		if err != nil {
			t.Fatal(err)
		}
		var h homeResp
		if err := json.Unmarshal(raw, &h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	// Self name + reset.
	if err := left.SetMyName("Desk Mac"); err != nil {
		t.Fatalf("SetMyName: %v", err)
	}
	if got := readHome(left).Self.Name; got != "Desk Mac" {
		t.Fatalf("self name got %q, want Desk Mac", got)
	}
	if err := left.SetMyName(""); err != nil {
		t.Fatalf("SetMyName reset: %v", err)
	}
	if got := readHome(left).Self.Name; got != "left" {
		t.Fatalf("self name reset got %q, want left", got)
	}
	// Self picture sharing + picture upload/fetch/reset.
	if err := left.SetWallpaperSharing(false); err != nil {
		t.Fatalf("SetWallpaperSharing(false): %v", err)
	}
	if readHome(left).Self.PictureShared {
		t.Fatal("expected picture_shared=false")
	}
	if err := left.SetWallpaperSharing(true); err != nil {
		t.Fatalf("SetWallpaperSharing(true): %v", err)
	}
	if !readHome(left).Self.PictureShared {
		t.Fatal("expected picture_shared=true")
	}
	picFile := filepath.Join(t.TempDir(), "wall.png")
	if err := os.WriteFile(picFile, makeTestPNG(t, 320, 200), 0600); err != nil {
		t.Fatal(err)
	}
	oldDialog := choosePictureDialog
	defer func() { choosePictureDialog = oldDialog }()
	choosePictureDialog = func(_ context.Context, _ string) (string, error) { return picFile, nil }
	if err := left.ChooseMyPicture(); err != nil {
		t.Fatalf("ChooseMyPicture: %v", err)
	}
	hLeft := readHome(left)
	if hLeft.Self.Picture == "" {
		t.Fatal("expected self.picture version after ChooseMyPicture")
	}
	if dataURL, err := left.Picture(hLeft.Self.Fingerprint, hLeft.Self.Picture); err != nil || !strings.HasPrefix(dataURL, "data:image/jpeg;base64,") {
		t.Fatalf("Picture(self) got err=%v prefix=%.32q", err, dataURL)
	}
	if err := left.ResetMyPicture(); err != nil {
		t.Fatalf("ResetMyPicture: %v", err)
	}
	// Pair left & right directly via loopback endpoints.
	leftSnap, err := left.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	rightSnap, err := right.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var lStat, rStat struct{ Name, Address, Fingerprint string }
	_ = json.Unmarshal(leftSnap.Status, &lStat)
	_ = json.Unmarshal(rightSnap.Status, &rStat)
	if err := left.Pair(rStat.Name, rStat.Address, rStat.Fingerprint); err != nil {
		t.Fatal(err)
	}
	if err := right.Pair(lStat.Name, lStat.Address, lStat.Fingerprint); err != nil {
		t.Fatal(err)
	}
	// Set label + chosen picture + reset on paired peer.
	if err := left.SetLabel(rStat.Name, rStat.Fingerprint, "Pocket"); err != nil {
		t.Fatalf("SetLabel: %v", err)
	}
	if people := readHome(left).People; len(people) != 1 || people[0].Label != "Pocket" {
		t.Fatalf("unexpected people after SetLabel: %+v", people)
	}
	if err := left.ChoosePicture(rStat.Name, rStat.Fingerprint); err != nil {
		t.Fatalf("ChoosePicture: %v", err)
	}
	p := readHome(left).People[0]
	if p.Picture == "" {
		t.Fatal("expected peer picture version after ChoosePicture")
	}
	if dataURL, err := left.Picture(rStat.Fingerprint, p.Picture); err != nil || !strings.HasPrefix(dataURL, "data:image/jpeg;base64,") {
		t.Fatalf("Picture(peer) got err=%v prefix=%.32q", err, dataURL)
	}
	if err := left.ResetPicture(rStat.Name, rStat.Fingerprint); err != nil {
		t.Fatalf("ResetPicture: %v", err)
	}
	// Send an image file left -> right, verify Thumbnail, DismissReceived, RestoreReceived, ClearReceived.
	recvDir := t.TempDir()
	if err := right.saveFolder(recvDir); err != nil {
		t.Fatal(err)
	}
	if err := right.SetMine(lStat.Name, lStat.Fingerprint, true); err != nil {
		t.Fatal(err)
	}
	if err := left.Send(rStat.Name, rStat.Fingerprint, []string{picFile}, ""); err != nil {
		t.Fatalf("Send: %v", err)
	}
	deadline := time.Now().Add(8 * time.Second)
	var rec homeResp
	for time.Now().Before(deadline) {
		rec = readHome(right)
		if len(rec.Received) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(rec.Received) != 1 {
		t.Fatalf("expected 1 received item, got %d", len(rec.Received))
	}
	item := rec.Received[0]
	thumb, err := right.Thumbnail(item.Path)
	if err != nil || !strings.HasPrefix(thumb, "data:image/jpeg;base64,") {
		t.Fatalf("Thumbnail(%s) got err=%v prefix=%.32q", item.Path, err, thumb)
	}
	keys := []ReceivedKey{{TransferKey: item.TransferKey, Digest: item.Digest}}
	if err := right.DismissReceived(keys); err != nil {
		t.Fatalf("DismissReceived: %v", err)
	}
	if len(readHome(right).Received) != 0 {
		t.Fatal("expected 0 received after dismiss")
	}
	if err := right.RestoreReceived(keys); err != nil {
		t.Fatalf("RestoreReceived: %v", err)
	}
	if len(readHome(right).Received) != 1 {
		t.Fatal("expected 1 received after restore")
	}
	if err := right.ClearReceived(); err != nil {
		t.Fatalf("ClearReceived: %v", err)
	}
	if len(readHome(right).Received) != 0 {
		t.Fatal("expected 0 received after clear")
	}
}
