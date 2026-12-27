package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	maxPictureUploadBytes = 20 << 20
	maxPictureReplyBytes  = 4 << 20
	maxThumbnailPixels    = 40_000_000
	thumbnailMaxSide      = 160
	videoThumbnailTimeout = 5 * time.Second
	wallpaperInterval     = 10 * time.Minute
	pictureCacheLimit     = 64
)

type cachedPicture struct {
	pin     string
	version string
	dataURL string
}

type wallpaperState struct {
	mu          sync.Mutex
	started     bool
	lastPath    string
	lastModTime time.Time
	lastSize    int64
	cache       []cachedPicture
}

var (
	platformWallpaperPath  = func() string { return "" }
	convertImageToJPEG     = func(path string) ([]byte, error) { return nil, errors.New("image conversion unavailable") }
	platformVideoThumbnail = func(context.Context, string, string, os.FileInfo) ([]byte, error) {
		return nil, errors.New("video thumbnails unavailable")
	}
	choosePictureDialog = func(ctx context.Context, title string) (string, error) {
		return runtime.OpenFileDialog(ctx, runtime.OpenDialogOptions{
			Title:   title,
			Filters: []runtime.FileFilter{{DisplayName: "Images", Pattern: "*.png;*.jpg;*.jpeg;*.gif;*.webp;*.heic;*.heif;*.bmp"}},
		})
	}
	wallpaperPollInterval = wallpaperInterval
)

// ReceivedKey identifies one received item for dismissal without confirmation.
type ReceivedKey struct {
	TransferKey string `json:"transfer_key"`
	Digest      string `json:"digest"`
}

func (a *App) SetMyName(name string) error {
	return a.request(context.Background(), http.MethodPost, "self/name", map[string]string{"name": name}, nil)
}

// SetMyKind says what this computer is.
func (a *App) SetMyKind(kind string) error {
	return a.request(context.Background(), http.MethodPost, "self/kind", map[string]string{"kind": kind}, nil)
}

func (a *App) SetWallpaperSharing(on bool) error {
	if err := a.request(context.Background(), http.MethodPost, "self/picture-sharing", map[string]bool{"on": on}, nil); err != nil {
		return err
	}
	if on {
		go a.syncWallpaperIfNeeded(context.Background(), true)
	}
	return nil
}

func (a *App) SetLabel(peer, pin, label string) error {
	return a.request(context.Background(), http.MethodPost, "peers/label", map[string]string{
		"peer": peer, "fingerprint": pin, "label": label,
	}, nil)
}

func (a *App) ChooseMyPicture() error {
	path, err := choosePictureDialog(a.ctx, "Choose a picture for this device")
	if err != nil || path == "" {
		return err
	}
	return a.uploadPictureFile("self/picture?source=chosen", path)
}

func (a *App) ResetMyPicture() error {
	return a.request(context.Background(), http.MethodDelete, "self/picture", nil, nil)
}

func (a *App) ChoosePicture(peer, pin string) error {
	if pin == "" {
		return errors.New("missing device")
	}
	path, err := choosePictureDialog(a.ctx, "Choose a picture for "+peer)
	if err != nil || path == "" {
		return err
	}
	return a.uploadPictureFile("peers/picture?fingerprint="+url.QueryEscape(pin), path)
}

func (a *App) ResetPicture(peer, pin string) error {
	if pin == "" {
		return errors.New("missing device")
	}
	return a.request(context.Background(), http.MethodDelete, "peers/picture?fingerprint="+url.QueryEscape(pin), nil, nil)
}

func (a *App) Picture(pin, version string) (string, error) {
	if pin == "" || version == "" {
		return "", nil
	}
	if cached, ok := a.getCachedPicture(pin, version); ok {
		return cached, nil
	}
	body, contentType, err := a.callBytes(context.Background(), http.MethodGet, "picture?fingerprint="+url.QueryEscape(pin), nil, "", maxPictureReplyBytes)
	if err != nil || len(body) == 0 {
		return "", nil
	}
	ct := strings.TrimSpace(strings.Split(contentType, ";")[0])
	if ct != "image/jpeg" && ct != "image/png" && ct != "image/gif" {
		ct = http.DetectContentType(body)
	}
	if ct != "image/jpeg" && ct != "image/png" && ct != "image/gif" {
		return "", nil
	}
	dataURL := "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(body)
	a.putCachedPicture(pin, version, dataURL)
	return dataURL, nil
}

func (a *App) getCachedPicture(pin, version string) (string, bool) {
	a.wallpaper.mu.Lock()
	defer a.wallpaper.mu.Unlock()
	for _, entry := range a.wallpaper.cache {
		if entry.pin == pin && entry.version == version {
			return entry.dataURL, true
		}
	}
	return "", false
}

func (a *App) putCachedPicture(pin, version, dataURL string) {
	a.wallpaper.mu.Lock()
	defer a.wallpaper.mu.Unlock()
	kept := a.wallpaper.cache[:0]
	for _, entry := range a.wallpaper.cache {
		if entry.pin != pin {
			kept = append(kept, entry)
		}
	}
	if len(kept) >= pictureCacheLimit {
		kept = kept[len(kept)-pictureCacheLimit+1:]
	}
	a.wallpaper.cache = append(kept, cachedPicture{pin: pin, version: version, dataURL: dataURL})
}

// DismissReceived hides every listed item without confirmation. Files stay untouched.
func (a *App) DismissReceived(keys []ReceivedKey) error {
	if len(keys) == 0 {
		return nil
	}
	var firstErr error
	for _, k := range keys {
		if !desktopDismissKey.MatchString(k.TransferKey) || !desktopDismissDigest.MatchString(k.Digest) {
			if firstErr == nil {
				firstErr = errors.New("invalid received item")
			}
			continue
		}
		if err := a.request(context.Background(), http.MethodPost, "inbox/dismiss", map[string]string{
			"transfer_key": k.TransferKey, "expected_digest": k.Digest,
		}, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// ClearReceived hides every received row without confirmation. Files stay untouched.
func (a *App) ClearReceived() error {
	return a.request(context.Background(), http.MethodPost, "inbox/clear", map[string]any{}, nil)
}

// RestoreReceived restores previously hidden received items (used by Undo).
func (a *App) RestoreReceived(keys []ReceivedKey) error {
	if len(keys) == 0 {
		return nil
	}
	var firstErr error
	for _, k := range keys {
		if !desktopDismissKey.MatchString(k.TransferKey) || !desktopDismissDigest.MatchString(k.Digest) {
			if firstErr == nil {
				firstErr = errors.New("invalid received item")
			}
			continue
		}
		if err := a.request(context.Background(), http.MethodPost, "inbox/restore", map[string]string{
			"transfer_key": k.TransferKey, "expected_digest": k.Digest,
		}, nil); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Thumbnail returns a 160px max JPEG data URL for JPEG/PNG/GIF files in the received list,
// and on macOS for supported video files (mp4, mov, m4v, mkv, webm).
// Anything else returns an empty string with no error.
func (a *App) Thumbnail(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	var list []inboxExport
	if err := a.request(context.Background(), http.MethodGet, "inbox", nil, &list); err != nil {
		return "", nil
	}
	listed := false
	for _, item := range list {
		if item.Path == path {
			listed = true
			break
		}
	}
	if !listed {
		return "", nil
	}
	f, err := a.openListedFile(path)
	if err != nil {
		return "", nil
	}
	defer f.Close()
	if ext := videoThumbnailExt(path); ext != "" {
		return a.videoThumbnailDataURL(path, f, ext), nil
	}
	return encodeThumbnail(f), nil
}

var videoThumbnailSlots = make(chan struct{}, 2)

func videoThumbnailExt(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".mp4", ".mov", ".m4v", ".mkv", ".webm":
		return ext
	default:
		return ""
	}
}

func (a *App) videoThumbnailDataURL(path string, f *os.File, ext string) string {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	realPath := path
	if !filepath.IsAbs(path) {
		rel, err := filepath.Rel("inbox", filepath.FromSlash(path))
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			return ""
		}
		realPath = filepath.Join(a.state, "inbox", rel)
	}
	if strings.ContainsRune(realPath, 0) {
		return ""
	}
	cur, err := os.Lstat(realPath)
	if err != nil || !cur.Mode().IsRegular() || !os.SameFile(info, cur) {
		return ""
	}
	// A list of videos asks for all of them at once; decode two at a time.
	videoThumbnailSlots <- struct{}{}
	defer func() { <-videoThumbnailSlots }()
	ctx, cancel := context.WithTimeout(context.Background(), videoThumbnailTimeout)
	defer cancel()
	pngBytes, err := platformVideoThumbnail(ctx, realPath, ext, info)
	if err != nil || len(pngBytes) == 0 {
		return ""
	}
	return encodeThumbnail(bytes.NewReader(pngBytes))
}

func encodeThumbnail(r io.ReadSeeker) string {
	cfg, format, err := image.DecodeConfig(r)
	if err != nil {
		return ""
	}
	if format != "jpeg" && format != "png" && format != "gif" {
		return ""
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxThumbnailPixels {
		return ""
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return ""
	}
	src, _, err := image.Decode(r)
	if err != nil {
		return ""
	}
	dst := scaleDown(src, thumbnailMaxSide)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 82}); err != nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func (a *App) openListedFile(path string) (*os.File, error) {
	if filepath.IsAbs(path) {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil, errors.New("not a regular file")
		}
		return os.Open(path)
	}
	rel, err := filepath.Rel("inbox", filepath.FromSlash(path))
	if err != nil || !filepath.IsLocal(rel) || rel == "." {
		return nil, errors.New("not an inbox file")
	}
	root, err := os.OpenRoot(filepath.Join(a.state, "inbox"))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return root.Open(rel)
}

func scaleDown(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	dw, dh := sw, sh
	if sw >= sh && sw > maxSide {
		dw = maxSide
		dh = max(1, (sh*maxSide+sw/2)/sw)
	} else if sh > sw && sh > maxSide {
		dh = maxSide
		dw = max(1, (sw*maxSide+sh/2)/sh)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// Box-average downsampling keeps thumbnails crisp without extra dependencies.
	for y := 0; y < dh; y++ {
		sy0 := b.Min.Y + y*sh/dh
		sy1 := b.Min.Y + (y+1)*sh/dh
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < dw; x++ {
			sx0 := b.Min.X + x*sw/dw
			sx1 := b.Min.X + (x+1)*sw/dw
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var rSum, gSum, bSum, aSum uint64
			var n uint64
			for sy := sy0; sy < sy1; sy++ {
				for sx := sx0; sx < sx1; sx++ {
					r, g, bl, al := src.At(sx, sy).RGBA()
					rSum += uint64(r)
					gSum += uint64(g)
					bSum += uint64(bl)
					aSum += uint64(al)
					n++
				}
			}
			if n == 0 {
				continue
			}
			// Composite over white if semi-transparent so JPEG has a clean matte.
			a := float64(aSum/n) / 65535.0
			r := uint8((float64(rSum/n)/65535.0 + (1 - a)) * 255.0)
			g := uint8((float64(gSum/n)/65535.0 + (1 - a)) * 255.0)
			bl := uint8((float64(bSum/n)/65535.0 + (1 - a)) * 255.0)
			dst.SetRGBA(x, y, color.RGBA{R: r, G: g, B: bl, A: 255})
		}
	}
	return dst
}

func (a *App) uploadPictureFile(route, path string) error {
	data, contentType, err := readPictureForUpload(path)
	if err != nil {
		return err
	}
	_, _, err = a.callBytes(context.Background(), http.MethodPut, route, data, contentType, 4096)
	return err
}

func readPictureForUpload(path string) ([]byte, string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, "", errors.New("that picture is not available")
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".heic" || ext == ".heif" {
		data, err := convertImageToJPEG(path)
		if err != nil {
			return nil, "", err
		}
		if len(data) == 0 || len(data) > maxPictureUploadBytes {
			return nil, "", errors.New("picture is too large")
		}
		return data, "image/jpeg", nil
	}
	if info.Size() <= 0 || info.Size() > maxPictureUploadBytes {
		return nil, "", errors.New("picture is too large")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPictureUploadBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxPictureUploadBytes {
		return nil, "", errors.New("picture is too large")
	}
	return data, http.DetectContentType(data), nil
}

func (a *App) callBytes(ctx context.Context, method, route string, payload []byte, contentType string, replyLimit int) ([]byte, string, error) {
	addr, token, err := a.loopbackControl()
	if err != nil {
		return nil, "", err
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+"/v1/"+route, body)
	if err != nil {
		return nil, "", errors.New("cannot construct daemon request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errors.New("local daemon did not respond")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", &daemonHTTPError{Status: resp.StatusCode, Detail: errorDetail(raw)}
	}
	if replyLimit <= 0 {
		replyLimit = maxPictureReplyBytes
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(replyLimit)+1))
	if err != nil {
		return nil, "", errors.New("cannot read daemon response")
	}
	if len(raw) > replyLimit {
		return nil, "", errors.New("daemon response exceeded size limit")
	}
	return raw, resp.Header.Get("Content-Type"), nil
}

func (a *App) startWallpaperLoop(ctx context.Context) {
	a.wallpaper.mu.Lock()
	if a.wallpaper.started {
		a.wallpaper.mu.Unlock()
		return
	}
	a.wallpaper.started = true
	a.wallpaper.mu.Unlock()
	go func() {
		// Brief delay lets the engine finish starting on launch.
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		if !a.WindowIsHidden() {
			a.syncWallpaperIfNeeded(ctx, false)
		}
		ticker := time.NewTicker(wallpaperPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !a.WindowIsHidden() {
					a.syncWallpaperIfNeeded(ctx, false)
				}
			}
		}
	}()
}

// syncWallpaperIfNeeded checks whether picture_shared is enabled and uploads
// the current desktop wallpaper if its path, size, or modification time changed.
// Missing wallpapers or unsupported formats are silently ignored.
func (a *App) syncWallpaperIfNeeded(ctx context.Context, force bool) {
	raw, err := a.fetchHome(ctx, "", false)
	if err != nil {
		return
	}
	var view struct {
		Self struct {
			Picture       string `json:"picture"`
			PictureShared *bool  `json:"picture_shared"`
		} `json:"self"`
	}
	if json.Unmarshal(raw, &view) != nil {
		return
	}
	if view.Self.PictureShared == nil || !*view.Self.PictureShared {
		return
	}
	path := platformWallpaperPath()
	if path == "" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	a.wallpaper.mu.Lock()
	same := a.wallpaper.lastPath == path && a.wallpaper.lastModTime.Equal(info.ModTime()) && a.wallpaper.lastSize == info.Size()
	a.wallpaper.mu.Unlock()
	if same && !force && view.Self.Picture != "" {
		return
	}
	data, contentType, err := readPictureForUpload(path)
	if err != nil {
		return
	}
	if _, _, err := a.callBytes(ctx, http.MethodPut, "self/picture?source=wallpaper", data, contentType, 4096); err != nil {
		return
	}
	a.wallpaper.mu.Lock()
	a.wallpaper.lastPath = path
	a.wallpaper.lastModTime = info.ModTime()
	a.wallpaper.lastSize = info.Size()
	a.wallpaper.mu.Unlock()
}
