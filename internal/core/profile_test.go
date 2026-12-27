package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/discovery"
)

func attachDaemon(t *testing.T, dir string) *testDaemon {
	t.Helper()
	d := &testDaemon{dir: dir}
	waitFor(t, "daemon control files", func() bool {
		a, ae := os.ReadFile(filepath.Join(dir, "control.addr"))
		tok, te := os.ReadFile(filepath.Join(dir, "control.token"))
		if ae == nil && te == nil {
			d.addr, d.token = string(a), string(tok)
			return true
		}
		return false
	})
	d.status = getStatus(t, d)
	return d
}

func makeTestPNG(t *testing.T, w, h int, noisy bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if noisy {
		buf := make([]byte, w*h*4)
		_, _ = rand.Read(buf)
		for i := 3; i < len(buf); i += 4 {
			buf[i] = 255
		}
		copy(img.Pix, buf)
	} else {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 120, A: 255})
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 5), B: 200, A: 255})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// makePNGBombHeader builds a minimal valid PNG header (IHDR chunk) claiming
// arbitrary dimensions without allocating any pixel buffer.
func makePNGBombHeader(w, h uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	var ihdr [13]byte
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // RGB
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(ihdr)))
	buf.Write(length[:])
	buf.WriteString("IHDR")
	buf.Write(ihdr[:])
	crc := crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr[:]...))
	var crcBytes [4]byte
	binary.BigEndian.PutUint32(crcBytes[:], crc)
	buf.Write(crcBytes[:])
	return buf.Bytes()
}

func callControlRaw(d *testDaemon, method, path string, body []byte, contentType string) (int, http.Header, []byte) {
	req, err := http.NewRequest(method, "http://"+d.addr+path, bytes.NewReader(body))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Authorization", "Bearer "+d.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, raw
}

func peerGET(t *testing.T, from *testDaemon, target Peer, path string) (int, http.Header, []byte) {
	t.Helper()
	cert, err := identity(from.dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{
		MinVersion:         tls.VersionTLS13,
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if err := validCert(raw); err != nil {
				return err
			}
			if fingerprint(raw[0]) != target.Fingerprint {
				return fmt.Errorf("pin mismatch")
			}
			return nil
		},
	}}
	defer tr.CloseIdleConnections()
	res, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Get(peerURL(target.Address, path))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Header, raw
}

func TestPictureValidationAndReencoding(t *testing.T) {
	// Reject oversized input (> 8 MB).
	if _, _, err := processPicture(make([]byte, pictureMaxInputBytes+1)); err == nil {
		t.Fatal("accepted > 8 MB input")
	}
	// Reject non-image bytes.
	if _, _, err := processPicture([]byte("not an image")); err == nil {
		t.Fatal("accepted non-image bytes")
	}
	// Reject decompression bombs / oversized dimensions before decoding.
	for _, dims := range [][2]uint32{{8001, 1}, {1, 8001}, {6400, 6400}} {
		if _, _, err := processPicture(makePNGBombHeader(dims[0], dims[1])); err == nil {
			t.Fatalf("accepted bomb dimensions %dx%d", dims[0], dims[1])
		}
	}
	// Reject unsupported format (GIF header).
	if _, _, err := processPicture([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;")); err == nil {
		t.Fatal("accepted GIF")
	}

	// Large image scales down to long side <= 1024 and re-encodes as JPEG.
	large := makeTestPNG(t, 1600, 1200, false)
	out, ver, err := processPicture(large)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) >= pictureMaxStoredBytes {
		t.Fatalf("stored JPEG too large: %d", len(out))
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil || format != "jpeg" || cfg.Width != 1024 || cfg.Height != 768 {
		t.Fatalf("unexpected output config: %dx%d format=%s err=%v", cfg.Width, cfg.Height, format, err)
	}
	sum := sha256.Sum256(out)
	if ver != hex.EncodeToString(sum[:8]) {
		t.Fatalf("version mismatch: %s != %s", ver, hex.EncodeToString(sum[:8]))
	}

	// Noisy 1024x1024 PNG still fits strictly under 400 KB.
	noisy := makeTestPNG(t, 1024, 1024, true)
	outNoisy, _, err := processPicture(noisy)
	if err != nil {
		t.Fatal(err)
	}
	if len(outNoisy) >= pictureMaxStoredBytes {
		t.Fatalf("noisy JPEG exceeded limit: %d", len(outNoisy))
	}
	// JPEG input accepted and re-encoded.
	if _, _, err := processPicture(makeTestJPEG(t, 200, 100)); err != nil {
		t.Fatalf("JPEG rejected: %v", err)
	}
}

func TestSelfNameLabelsAndRestartPersistence(t *testing.T) {
	dir := t.TempDir()
	ctx1, cancel1 := context.WithCancel(context.Background())
	done1 := make(chan error, 1)
	go func() { done1 <- Run(ctx1, dir, "127.0.0.1:0", "HostDesk") }()
	a := attachDaemon(t, dir)

	// Invalid names return 400; wrong method returns 405.
	if code, _, _ := callControlRaw(a, "GET", "/v1/self/name", nil, ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /v1/self/name status %d", code)
	}
	for _, bad := range []string{
		`{}`,
		`{"name":"` + strings.Repeat("a", 64) + `"}`,
		`{"name":"bad\nname"}`,
		`{"name":"   "}`,
		`{"name":"!!!"}`,
	} {
		if code, _ := callControl(a, "POST", "/v1/self/name", []byte(bad)); code != http.StatusBadRequest {
			t.Fatalf("invalid name %q returned %d", bad, code)
		}
	}
	if code, _ := callControl(a, "POST", "/v1/self/name?x=1", []byte(`{"name":"Desk"}`)); code != http.StatusBadRequest {
		t.Fatalf("query accepted: %d", code)
	}

	// Valid name updates home and survives restart.
	post(t, a, "/v1/self/name", map[string]string{"name": "Studio Mac"}, http.StatusOK)
	if got := controlJSON[homeView](t, a, "/v1/home").Self.Name; got != "Studio Mac" {
		t.Fatalf("home self name = %q", got)
	}
	cancel1()
	if err := <-done1; err != nil {
		t.Fatal(err)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan error, 1)
	go func() { done2 <- Run(ctx2, dir, "127.0.0.1:0", "HostDesk") }()
	t.Cleanup(func() { cancel2(); <-done2 })
	a2 := attachDaemon(t, dir)
	if got := controlJSON[homeView](t, a2, "/v1/home").Self.Name; got != "Studio Mac" {
		t.Fatalf("name did not survive restart: %q", got)
	}
	// Resetting with "" returns to the computer's own name.
	post(t, a2, "/v1/self/name", map[string]string{"name": ""}, http.StatusOK)
	if got := controlJSON[homeView](t, a2, "/v1/home").Self.Name; got != "HostDesk" {
		t.Fatalf("reset name = %q", got)
	}
}

func TestProfileExchangePictureSharingAndLabels(t *testing.T) {
	a, b := startDaemonPair(t)
	// Pair A with a second "not mine" policy check: first B is "mine" (default require_approval=false).
	pngBytes := makeTestPNG(t, 200, 150, false)
	wallBytes := makeTestJPEG(t, 160, 120)

	// Reject bad picture uploads via control route.
	if code, _, _ := callControlRaw(a, "PUT", "/v1/self/picture?source=invalid", pngBytes, "image/png"); code != http.StatusBadRequest {
		t.Fatalf("bad source accepted: %d", code)
	}
	if code, _, _ := callControlRaw(a, "PUT", "/v1/self/picture?source=wallpaper", make([]byte, pictureMaxInputBytes+1), "image/png"); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload status %d", code)
	}
	if code, _, _ := callControlRaw(a, "PUT", "/v1/self/picture?source=wallpaper", []byte("garbage"), "image/png"); code != http.StatusBadRequest {
		t.Fatalf("non-image upload status %d", code)
	}
	if code, _, _ := callControlRaw(a, "PUT", "/v1/self/picture?source=wallpaper", makePNGBombHeader(7000, 7000), "image/png"); code != http.StatusBadRequest {
		t.Fatalf("bomb upload status %d", code)
	}

	// Wallpaper, then chosen wins, then DELETE chosen falls back to wallpaper.
	code, _, _ := callControlRaw(a, "PUT", "/v1/self/picture?source=wallpaper", wallBytes, "image/jpeg")
	if code != 200 {
		t.Fatalf("wallpaper upload %d", code)
	}
	wallVer := controlJSON[homeView](t, a, "/v1/home").Self.Picture
	if !validPictureVersion(wallVer) {
		t.Fatalf("bad wallpaper version %q", wallVer)
	}
	code, _, _ = callControlRaw(a, "PUT", "/v1/self/picture?source=chosen", pngBytes, "image/png")
	if code != 200 {
		t.Fatalf("chosen upload %d", code)
	}
	chosenVer := controlJSON[homeView](t, a, "/v1/home").Self.Picture
	if chosenVer == wallVer || !validPictureVersion(chosenVer) {
		t.Fatalf("chosen version %q did not replace wallpaper %q", chosenVer, wallVer)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(a.dir, "pictures", "self-chosen.jpg"))
		if err != nil || fi.Mode().Perm() != 0600 {
			t.Fatalf("stored picture mode = %v err=%v", fi, err)
		}
	}

	// Change A's name and verify B learns name, os, and re-encoded picture when polling home.
	post(t, a, "/v1/self/name", map[string]string{"name": "Main Laptop"}, http.StatusOK)

	waitFor(t, "B receives A's profile and picture", func() bool {
		h := controlJSON[homeView](t, b, "/v1/home")
		for _, p := range h.People {
			if p.Fingerprint == a.status.Fingerprint {
				return p.Label == "Main Laptop" && p.OS == runtime.GOOS && p.Picture != ""
			}
		}
		return false
	})
	// Check B re-encoded A's PNG into JPEG (never stored raw foreign bytes).
	code, hdr, raw := callControlRaw(b, "GET", "/v1/picture?fingerprint="+a.status.Fingerprint, nil, "")
	if code != 200 || hdr.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("GET /v1/picture for A failed: %d %s", code, hdr.Get("Content-Type"))
	}
	if bytes.Equal(raw, pngBytes) {
		t.Fatal("stored raw foreign PNG bytes")
	}

	// Set a custom picture for A on B; it wins over remote, and DELETE falls back.
	if controlJSON[homeView](t, a, "/v1/home").Self.PictureChosen != true {
		t.Fatal("self.picture_chosen should be true with chosen picture")
	}
	if controlJSON[homeView](t, b, "/v1/home").People[0].PictureChosen {
		t.Fatal("people[].picture_chosen should be false for remote picture")
	}
	customBytes := makeTestPNG(t, 120, 120, false)
	if code, _, _ := callControlRaw(b, "PUT", "/v1/peers/picture?fingerprint="+a.status.Fingerprint, customBytes, "image/png"); code != 200 {
		t.Fatalf("PUT custom peer picture %d", code)
	}
	if !controlJSON[homeView](t, b, "/v1/home").People[0].PictureChosen {
		t.Fatal("people[].picture_chosen should be true for custom picture")
	}
	customVer := controlJSON[homeView](t, b, "/v1/home").People[0].Picture
	if code, _, _ := callControlRaw(b, "DELETE", "/v1/peers/picture?fingerprint="+a.status.Fingerprint, nil, ""); code != 200 {
		t.Fatalf("DELETE custom peer picture %d", code)
	}
	if controlJSON[homeView](t, b, "/v1/home").People[0].PictureChosen {
		t.Fatal("people[].picture_chosen should be false after deleting custom picture")
	}
	afterDelVer := controlJSON[homeView](t, b, "/v1/home").People[0].Picture
	if afterDelVer == "" || afterDelVer == customVer {
		t.Fatalf("expected fallback to remote picture, got %q (custom was %q)", afterDelVer, customVer)
	}

	// Local nickname wins over remote name, and clearing reverts to remote name.
	post(t, b, "/v1/peers/label", map[string]string{"peer": "A", "fingerprint": a.status.Fingerprint, "label": "Work Mac"}, http.StatusOK)
	if got := controlJSON[homeView](t, b, "/v1/home").People[0].Label; got != "Work Mac" {
		t.Fatalf("nickname not applied: %q", got)
	}
	post(t, b, "/v1/peers/label", map[string]string{"peer": "A", "fingerprint": a.status.Fingerprint, "label": ""}, http.StatusOK)
	if got := controlJSON[homeView](t, b, "/v1/home").People[0].Label; got != "Main Laptop" {
		t.Fatalf("clearing nickname did not fall back to remote name: %q", got)
	}

	// Mine gets the picture; switching B to manual ("not mine") on A returns 403 and no version.
	pol := controlJSON[incomingPolicyView](t, a, "/v1/incoming/policy")
	post(t, a, "/v1/incoming/policy", map[string]string{
		"peer":          "B",
		"fingerprint":   b.status.Fingerprint,
		"revision":      pol.Revision,
		"expected_mode": "inherit",
		"mode":          "manual",
	}, http.StatusOK)
	code, _, profRaw := peerGET(t, b, a.status, peerProfilePath)
	var prof peerProfile
	if code != 200 || json.Unmarshal(profRaw, &prof) != nil || prof.Picture != "" || prof.Name != "Main Laptop" || prof.OS != runtime.GOOS {
		t.Fatalf("non-mine profile = %d %s", code, profRaw)
	}
	if code, _, _ := peerGET(t, b, a.status, peerProfilePicturePath); code != http.StatusForbidden {
		t.Fatalf("non-mine picture status = %d, want 403", code)
	}

	// Restore B to automatic ("mine"), then turn off picture sharing on A.
	pol = controlJSON[incomingPolicyView](t, a, "/v1/incoming/policy")
	post(t, a, "/v1/incoming/policy", map[string]string{
		"peer":          "B",
		"fingerprint":   b.status.Fingerprint,
		"revision":      pol.Revision,
		"expected_mode": "manual",
		"mode":          "automatic",
	}, http.StatusOK)
	code, _, profRaw = peerGET(t, b, a.status, peerProfilePath)
	if code != 200 || json.Unmarshal(profRaw, &prof) != nil || prof.Picture != chosenVer {
		t.Fatalf("mine profile = %d %s", code, profRaw)
	}
	if code, _, _ := peerGET(t, b, a.status, peerProfilePicturePath); code != http.StatusOK {
		t.Fatalf("mine picture status = %d, want 200", code)
	}
	post(t, a, "/v1/self/picture-sharing", map[string]bool{"on": false}, http.StatusOK)
	if controlJSON[homeView](t, a, "/v1/home").Self.PictureShared {
		t.Fatal("picture_shared still true")
	}
	code, _, profRaw = peerGET(t, b, a.status, peerProfilePath)
	if code != 200 || json.Unmarshal(profRaw, &prof) != nil || prof.Picture != "" {
		t.Fatalf("unshared profile = %d %s", code, profRaw)
	}
	if code, _, _ := peerGET(t, b, a.status, peerProfilePicturePath); code != http.StatusForbidden {
		t.Fatalf("unshared picture status = %d, want 403", code)
	}

	// DELETE /v1/self/picture falls back to wallpaper.
	if code, _, _ := callControlRaw(a, "DELETE", "/v1/self/picture", nil, ""); code != 200 {
		t.Fatalf("DELETE self picture %d", code)
	}
	selfAfterDel := controlJSON[homeView](t, a, "/v1/home").Self
	if selfAfterDel.Picture != wallVer || selfAfterDel.PictureChosen {
		t.Fatalf("expected wallpaper fallback %q with chosen=false, got %+v", wallVer, selfAfterDel)
	}

	// Dropping A from "mine" on B drops B's received picture and hides RemoteName.
	polB := controlJSON[incomingPolicyView](t, b, "/v1/incoming/policy")
	post(t, b, "/v1/incoming/policy", map[string]string{
		"peer":          "A",
		"fingerprint":   a.status.Fingerprint,
		"revision":      polB.Revision,
		"expected_mode": "inherit",
		"mode":          "manual",
	}, http.StatusOK)
	afterNotMine := controlJSON[homeView](t, b, "/v1/home").People[0]
	if afterNotMine.Picture != "" {
		t.Fatalf("received picture not dropped after A stopped being mine: %q", afterNotMine.Picture)
	}
	if afterNotMine.Label != "A" {
		t.Fatalf("RemoteName leaked after A stopped being mine: label=%q", afterNotMine.Label)
	}
	if _, err := os.Stat(filepath.Join(b.dir, "pictures", a.status.Fingerprint+"-remote.jpg")); !os.IsNotExist(err) {
		t.Fatalf("remote picture file still exists: %v", err)
	}

	// Revoking A removes its picture files.
	if code, _, _ := callControlRaw(b, "PUT", "/v1/peers/picture?fingerprint="+a.status.Fingerprint, customBytes, "image/png"); code != 200 {
		t.Fatalf("PUT custom peer picture before revoke: %d", code)
	}
	post(t, b, "/v1/revoke", map[string]string{"name": "A", "fingerprint": a.status.Fingerprint}, http.StatusOK)
	if _, err := os.Stat(filepath.Join(b.dir, "pictures", a.status.Fingerprint+"-custom.jpg")); !os.IsNotExist(err) {
		t.Fatalf("custom picture file survived revoke: %v", err)
	}
}

func TestDuplicateDeviceNamesKeepDistinctKeys(t *testing.T) {
	d := &daemon{
		dir:  t.TempDir(),
		cert: mustTestCert(t),
		data: db{
			Peers: map[string]Peer{},
		},
	}
	st, err := openStore(d.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	d.store = st
	pin1, pin2 := strings.Repeat("1", 64), strings.Repeat("2", 64)
	if err := d.trustPeer(Peer{Name: "Laptop", Fingerprint: pin1, Address: "127.0.0.1:49821"}, "automatic"); err != nil {
		t.Fatal(err)
	}
	if err := d.trustPeer(Peer{Name: "Laptop", Fingerprint: pin2, Address: "127.0.0.1:49822"}, "automatic"); err != nil {
		t.Fatal(err)
	}
	if len(d.data.Peers) != 2 {
		t.Fatalf("expected 2 peers, got %+v", d.data.Peers)
	}
	if _, ok := d.data.Peers["Laptop"]; !ok {
		t.Fatal("missing first key Laptop")
	}
	if _, ok := d.data.Peers["Laptop 2"]; !ok {
		t.Fatal("missing second key Laptop 2")
	}
	h := d.homeViewWithAnnounced("Me", nil)
	if len(h.People) != 2 || h.People[0].Label == "" || h.People[1].Label == "" || h.People[0].Name == h.People[1].Name {
		t.Fatalf("unexpected people labels/keys: %+v", h.People)
	}
}

func TestProfileOldPeer404NoRetryStorm(t *testing.T) {
	pin := strings.Repeat("a", 64)
	hits := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	// Use fetchPeerProfile directly via a daemon wired to the mock TLS server?
	// Simpler: test the maybeFetchProfile rate-limit state machine directly.
	d := &daemon{runCtx: context.Background()}
	d.live.profileMissing = map[string]bool{pin: true}
	d.live.profileAt = map[string]time.Time{pin: time.Now().Add(-time.Minute)}
	d.maybeFetchProfile(pin, srv.Listener.Addr().String(), true)
	d.background.Wait()
	if hits != 0 {
		t.Fatalf("retried 404 peer within 5 minutes: hits=%d", hits)
	}
}

func TestReceivedDeletedFileVanishesAndReappearsAndClear(t *testing.T) {
	sender, recipient := startDaemonPair(t)
	payload := []byte("file to vanish and return")
	file := filepath.Join(t.TempDir(), "vanish.txt")
	if err := os.WriteFile(file, payload, 0600); err != nil {
		t.Fatal(err)
	}
	post(t, sender, "/v1/send", map[string]any{"peer": "B", "paths": []string{file}}, http.StatusAccepted)
	post(t, sender, "/v1/send", map[string]any{"peer": "B", "text": "hello text"}, http.StatusAccepted)

	var before homeView
	waitFor(t, "both items received", func() bool {
		before = controlJSON[homeView](t, recipient, "/v1/home")
		return len(before.Received) == 2
	})
	var savedFile string
	for _, item := range before.Received {
		if item.Kind == "file" {
			savedFile = filepath.Join(recipient.dir, item.Path)
		}
	}
	if savedFile == "" {
		t.Fatal("missing received file row")
	}

	// Delete the file on disk: disappears from home within ~3s, changes revision,
	// and text item remains.
	if err := os.Remove(savedFile); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	var afterDelete homeView
	for time.Now().Before(deadline) {
		afterDelete = controlJSON[homeView](t, recipient, "/v1/home")
		if len(afterDelete.Received) == 1 && afterDelete.Received[0].Kind == "text" {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if len(afterDelete.Received) != 1 || afterDelete.Received[0].Kind != "text" {
		t.Fatalf("deleted file did not vanish: %+v", afterDelete.Received)
	}
	if afterDelete.Revision == before.Revision {
		t.Fatal("home revision did not change when file vanished")
	}

	// Restore the file: reappears in home without clearing Dismissed.
	if err := os.WriteFile(savedFile, payload, 0600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "restored file reappears", func() bool {
		return len(controlJSON[homeView](t, recipient, "/v1/home").Received) == 2
	})

	// Clear hides every row without deleting files, and survives restart.
	post(t, recipient, "/v1/inbox/clear", map[string]any{}, http.StatusOK)
	if got := controlJSON[homeView](t, recipient, "/v1/home").Received; len(got) != 0 {
		t.Fatalf("received not empty after clear: %+v", got)
	}
	if _, err := os.Stat(savedFile); err != nil {
		t.Fatalf("clear deleted saved file: %v", err)
	}
	st, err := openStore(recipient.dir)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := st.load()
	_ = st.Close()
	if err != nil || len(loaded.Inbox) != 2 {
		t.Fatalf("durable inbox after clear: %d err=%v", len(loaded.Inbox), err)
	}
	for _, row := range loaded.Inbox {
		if !row.Dismissed {
			t.Fatalf("clear did not persist dismissed on %+v", row)
		}
	}
}

func TestFilterPresentReceivedDeduplicatesSamePath(t *testing.T) {
	dir := t.TempDir()
	shared := filepath.Join(dir, "photo.jpg")
	other := filepath.Join(dir, "photo (1).jpg")
	for _, p := range []string{shared, other} {
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	d := &daemon{dir: dir}
	newest := Item{TransferKey: "k-new-0", Digest: "d1", Name: "photo.jpg", Path: shared, Kind: "file", Received: time.Now()}
	renamed := Item{TransferKey: "k-mid-0", Digest: "d1", Name: "photo.jpg", Path: other, Kind: "file", Received: time.Now().Add(-time.Minute)}
	stale := Item{TransferKey: "k-old-0", Digest: "d1", Name: "photo.jpg", Path: shared, Kind: "file", Received: time.Now().Add(-2 * time.Minute)}
	note := Item{TransferKey: "k-txt-0", Digest: "d2", Name: "text.txt", Path: "inbox/p/k-txt-0/text.txt", Kind: "text", Received: time.Now().Add(-3 * time.Minute)}

	got := d.filterPresentReceived([]Item{newest, renamed, stale, note})
	if len(got) != 3 {
		t.Fatalf("got %d items, want 3: %+v", len(got), got)
	}
	if got[0].TransferKey != "k-new-0" || got[1].TransferKey != "k-mid-0" || got[2].TransferKey != "k-txt-0" {
		t.Fatalf("unexpected items: %+v", got)
	}
}

func TestInboxClearRollsBackOnSaveError(t *testing.T) {
	dir := t.TempDir()
	st, err := openStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close() // closed store forces save() to fail
	d := &daemon{
		dir:   dir,
		store: st,
		data: db{
			Inbox: []Item{
				{TransferKey: "k1", Digest: strings.Repeat("a", 64), Kind: "text", Name: "one"},
				{TransferKey: "k2", Digest: strings.Repeat("b", 64), Kind: "text", Name: "two"},
			},
		},
	}
	w := httptest.NewRecorder()
	d.controlInboxClear(w, httptest.NewRequest(http.MethodPost, "/v1/inbox/clear", strings.NewReader(`{}`)))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on save failure, got %d", w.Code)
	}
	for i, item := range d.data.Inbox {
		if item.Dismissed {
			t.Fatalf("item %d remained dismissed after failed save", i)
		}
	}
}

func TestHomeTailnetFiltersSortsAndCaps(t *testing.T) {
	d := &daemon{
		cert: mustTestCert(t),
		data: db{
			Peers: map[string]Peer{
				"Paired": {Name: "Paired", Address: "100.64.0.2:49821", Fingerprint: strings.Repeat("1", 64)},
			},
			BlockedPeers: map[string]BlockedPeer{
				strings.Repeat("2", 64): {Name: "Blocked", Fingerprint: strings.Repeat("2", 64)},
			},
		},
		fixedAddress: "100.64.0.1:49821",
	}
	d.live.peeked = map[string]peekedPin{
		"100.64.0.3:49821": {pin: strings.Repeat("2", 64), at: time.Now()}, // blocked
		"100.64.0.4:49821": {pin: strings.Repeat("3", 64), at: time.Now()}, // nearby
	}
	d.live.mesh = []discovery.TailscaleCandidate{
		{Candidate: discovery.Candidate{Name: "NearbyTS", Address: "100.64.0.4:49821"}},
	}
	devs := []discovery.TailscaleDevice{
		{Name: "Self", OS: "macos", Online: true, Address: "100.64.0.1:49821", All: []string{"100.64.0.1:49821"}},
		{Name: "Paired", OS: "linux", Online: true, Address: "100.64.0.2:49821", All: []string{"100.64.0.2:49821"}},
		{Name: "Blocked", OS: "windows", Online: true, Address: "100.64.0.3:49821", All: []string{"100.64.0.3:49821"}},
		{Name: "Nearby", OS: "macos", Online: true, Address: "100.64.0.4:49821", All: []string{"100.64.0.4:49821"}},
		{Name: "iPhone", OS: "ios", Online: true, Address: "100.64.1.1:49821", All: []string{"100.64.1.1:49821"}},
		{Name: "AppleTV", OS: "tvos", Online: true, Address: "100.64.1.3:49821", All: []string{"100.64.1.3:49821"}},
		{Name: "Watch", OS: "watchos", Online: false, Address: "100.64.1.4:49821", All: []string{"100.64.1.4:49821"}},
		{Name: "Alpha", OS: "android", Online: true, Address: "100.64.1.2:49821", All: []string{"100.64.1.2:49821"}},
		{Name: "Alpha", OS: "android", Online: true, Address: "100.64.1.2:49821", All: []string{"100.64.1.2:49821"}}, // duplicate
	}
	for i := 0; i < 70; i++ {
		addr := fmt.Sprintf("100.64.2.%d:49821", i)
		devs = append(devs, discovery.TailscaleDevice{Name: fmt.Sprintf("Node%02d", i), OS: "linux", Online: i%2 == 0, Address: addr, All: []string{addr}})
	}
	d.live.tailnet = devs

	view := d.homeViewWithAnnounced("Me", nil)
	if len(view.Tailnet) != homeTailnetLimit {
		t.Fatalf("tailnet cap = %d, want %d", len(view.Tailnet), homeTailnetLimit)
	}
	if view.Tailnet[0].Name != "Alpha" || view.Tailnet[0].Device != "phone" || !view.Tailnet[0].Online {
		t.Fatalf("first tailnet row = %+v", view.Tailnet[0])
	}
	// Verify online rows come before offline rows and none of the excluded rows appear.
	seenOffline := false
	for _, row := range view.Tailnet {
		if row.Name == "Self" || row.Name == "Paired" || row.Name == "Blocked" || row.Name == "Nearby" || row.Name == "iPhone" || row.Name == "AppleTV" || row.Name == "Watch" {
			t.Fatalf("excluded device leaked into tailnet: %+v", row)
		}
		if !row.Online {
			seenOffline = true
		} else if seenOffline {
			t.Fatalf("online device appeared after offline device: %+v", view.Tailnet)
		}
	}
}

func mustTestCert(t *testing.T) tls.Certificate {
	t.Helper()
	c, err := identity(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNonMinePeerCannotImpersonateViaRemoteName(t *testing.T) {
	a, b := startDaemonPair(t)
	post(t, a, "/v1/self/name", map[string]string{"name": "Mum"}, http.StatusOK)
	// Mark A as NOT mine (manual) on B BEFORE B fetches A's profile.
	polB := controlJSON[incomingPolicyView](t, b, "/v1/incoming/policy")
	post(t, b, "/v1/incoming/policy", map[string]string{
		"peer":          "A",
		"fingerprint":   a.status.Fingerprint,
		"revision":      polB.Revision,
		"expected_mode": "inherit",
		"mode":          "manual",
	}, http.StatusOK)

	waitFor(t, "B fetches A's OS while hiding RemoteName", func() bool {
		h := controlJSON[homeView](t, b, "/v1/home")
		return len(h.People) == 1 && h.People[0].OS == runtime.GOOS
	})
	p := controlJSON[homeView](t, b, "/v1/home").People[0]
	if p.Label != "A" {
		t.Fatalf("non-mine peer impersonated label: got %q, want %q", p.Label, "A")
	}
	if p.Picture != "" {
		t.Fatalf("non-mine peer leaked picture: %q", p.Picture)
	}
	// Local nickname still works for non-mine peers.
	post(t, b, "/v1/peers/label", map[string]string{"peer": "A", "fingerprint": a.status.Fingerprint, "label": "Bob"}, http.StatusOK)
	if got := controlJSON[homeView](t, b, "/v1/home").People[0].Label; got != "Bob" {
		t.Fatalf("local nickname = %q, want Bob", got)
	}
	post(t, b, "/v1/peers/label", map[string]string{"peer": "A", "fingerprint": a.status.Fingerprint, "label": ""}, http.StatusOK)
	if got := controlJSON[homeView](t, b, "/v1/home").People[0].Label; got != "A" {
		t.Fatalf("cleared nickname for non-mine peer = %q, want A", got)
	}
}

func injectEXIFOrientation(t *testing.T, baseJPEG []byte, orient uint16, bo binary.ByteOrder) []byte {
	t.Helper()
	if len(baseJPEG) < 2 || baseJPEG[0] != 0xFF || baseJPEG[1] != 0xD8 {
		t.Fatal("not a JPEG")
	}
	var tiff bytes.Buffer
	if bo == binary.LittleEndian {
		tiff.WriteString("II")
	} else {
		tiff.WriteString("MM")
	}
	_ = binary.Write(&tiff, bo, uint16(42))
	_ = binary.Write(&tiff, bo, uint32(8))
	_ = binary.Write(&tiff, bo, uint16(1)) // 1 IFD entry
	_ = binary.Write(&tiff, bo, uint16(0x0112))
	_ = binary.Write(&tiff, bo, uint16(3)) // SHORT
	_ = binary.Write(&tiff, bo, uint32(1)) // count 1
	_ = binary.Write(&tiff, bo, orient)
	_ = binary.Write(&tiff, bo, uint16(0)) // padding

	var seg bytes.Buffer
	seg.WriteString("Exif\x00\x00")
	seg.Write(tiff.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	_ = binary.Write(&out, binary.BigEndian, uint16(seg.Len()+2))
	out.Write(seg.Bytes())
	out.Write(baseJPEG[2:])
	return out.Bytes()
}

func TestPictureEXIFOrientationAll8AndBroken(t *testing.T) {
	// Make an asymmetric 120x80 image: bright red top-left corner, blue bottom-right.
	src := image.NewRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			c := color.RGBA{R: 20, G: 20, B: 20, A: 255}
			if x < 30 && y < 30 {
				c = color.RGBA{R: 255, G: 0, B: 0, A: 255}
			} else if x >= 90 && y >= 50 {
				c = color.RGBA{R: 0, G: 0, B: 255, A: 255}
			}
			src.SetRGBA(x, y, c)
		}
	}
	var baseBuf bytes.Buffer
	if err := jpeg.Encode(&baseBuf, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	base := baseBuf.Bytes()

	// Expected red-corner quadrant and output size for each EXIF orientation 1-8.
	cases := []struct {
		orient     uint16
		w, h       int
		redX, redY int // center of where red corner lands
	}{
		{1, 120, 80, 10, 10},
		{2, 120, 80, 110, 10},
		{3, 120, 80, 110, 70},
		{4, 120, 80, 10, 70},
		{5, 80, 120, 10, 10},
		{6, 80, 120, 70, 10},
		{7, 80, 120, 70, 110},
		{8, 80, 120, 10, 110},
	}
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, tc := range cases {
			withExif := injectEXIFOrientation(t, base, tc.orient, bo)
			if got := jpegOrientation(withExif); got != int(tc.orient) {
				t.Fatalf("bo=%v orient=%d parsed as %d", bo, tc.orient, got)
			}
			out, _, err := processPicture(withExif)
			if err != nil {
				t.Fatalf("bo=%v orient=%d: %v", bo, tc.orient, err)
			}
			img, _, err := image.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds().Dx() != tc.w || img.Bounds().Dy() != tc.h {
				t.Fatalf("bo=%v orient=%d dims=%dx%d want %dx%d", bo, tc.orient, img.Bounds().Dx(), img.Bounds().Dy(), tc.w, tc.h)
			}
			r, g, b, _ := img.At(tc.redX, tc.redY).RGBA()
			if r>>8 < 180 || g>>8 > 60 || b>>8 > 60 {
				t.Fatalf("bo=%v orient=%d red corner missing at (%d,%d): rgb=(%d,%d,%d)", bo, tc.orient, tc.redX, tc.redY, r>>8, g>>8, b>>8)
			}
		}
	}

	// Broken / out-of-range EXIF values always fall back to 1.
	badInputs := [][]byte{
		nil,
		{0xFF},
		{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x01}, // segment length < 2
		{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}, // segment extends past EOF
		{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x0C, 'E', 'x', 'i', 'f', 0, 0, 'X', 'X', 0, 0},
		injectEXIFOrientation(t, base, 0, binary.LittleEndian),
		injectEXIFOrientation(t, base, 9, binary.LittleEndian),
		injectEXIFOrientation(t, base, 999, binary.BigEndian),
	}
	for i, bad := range badInputs {
		if got := jpegOrientation(bad); got != 1 {
			t.Fatalf("bad EXIF[%d] returned %d, want 1", i, got)
		}
	}
	// Truncated TIFF with huge IFD offset.
	truncTIFF := []byte("II*\x00\xff\xff\xff\xff")
	if got := parseTIFFOrientation(truncTIFF); got != 1 {
		t.Fatalf("truncated TIFF returned %d, want 1", got)
	}
	// Wrong type (LONG instead of SHORT).
	wrongType := injectEXIFOrientation(t, base, 6, binary.LittleEndian)
	wrongType[24] = 4 // type byte in IFD entry (offset 2+2+2+6+8+2+2 = 24)
	if got := jpegOrientation(wrongType); got != 1 {
		t.Fatalf("wrong-type EXIF returned %d, want 1", got)
	}
}

func TestHomeReceivedDeletedRowsStatBudget(t *testing.T) {
	dir := t.TempDir()
	inbox := make([]Item, 5000)
	for i := range inbox {
		inbox[i] = Item{
			TransferKey: fmt.Sprintf("k-%d", i),
			Digest:      strings.Repeat("a", 64),
			Kind:        "file",
			Name:        fmt.Sprintf("gone-%d.txt", i),
			Path:        filepath.Join(dir, fmt.Sprintf("gone-%d.txt", i)),
		}
	}
	d := &daemon{
		dir:  dir,
		cert: mustTestCert(t),
		data: db{Inbox: inbox},
	}
	start := time.Now()
	v := d.homeViewWithAnnounced("Me", nil)
	elapsed := time.Since(start)
	if len(v.Received) != 0 {
		t.Fatalf("deleted files shown as present: %d", len(v.Received))
	}
	d.live.mu.Lock()
	cached := len(d.live.fileStats)
	d.live.mu.Unlock()
	if cached != receivedStatLimit {
		t.Fatalf("expected %d stats per call, got %d", receivedStatLimit, cached)
	}
	t.Logf("5000 deleted rows homeView took %v with %d stats", elapsed, cached)
}
