package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const desktopClipboardPNGMax = 8 << 20

type ClipboardPNGSave struct {
	Saved   bool              `json:"saved"`
	Preview *ClipboardPreview `json:"preview,omitempty"`
}

type desktopClipboardPNGReply struct {
	typedClipboardMetadata
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Text        string `json:"text"`
	PNG         []byte `json:"png"`
	FileRef     any    `json:"file_ref"`
	FileRequest any    `json:"file_request"`
}

func (r desktopClipboardPNGReply) verifiedPNG() bool {
	if r.Format != "png" || r.Text != "" || r.Size == 0 || r.Size > desktopClipboardPNGMax || r.Size != len(r.PNG) {
		return false
	}
	sum := sha256.Sum256(r.PNG)
	if r.Digest != hex.EncodeToString(sum[:]) {
		return false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(r.PNG))
	if err != nil || cfg.Width != r.Width || cfg.Height != r.Height || cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > 4096 || cfg.Height > 4096 || cfg.Width*cfg.Height > 8<<20 {
		return false
	}
	data := bytes.NewReader(r.PNG)
	decoded, err := png.Decode(data)
	return err == nil && data.Len() == 0 && decoded.Bounds().Dx() == cfg.Width && decoded.Bounds().Dy() == cfg.Height
}

func (a *App) saveClipboardPNG(ctx context.Context, peer, pin string, choose func() (string, error)) (ClipboardPNGSave, error) {
	if peer == "" || !validBookPin(pin) {
		return ClipboardPNGSave{}, errors.New("select a verified peer")
	}
	if !a.pngSaveMu.TryLock() {
		return ClipboardPNGSave{}, errors.New("already saving a clipboard PNG")
	}
	defer a.pngSaveMu.Unlock()
	target, err := choose()
	if err != nil {
		return ClipboardPNGSave{}, errors.New("could not choose a PNG destination")
	}
	if target == "" {
		return ClipboardPNGSave{}, nil
	}
	if !filepath.IsAbs(target) || !filepath.IsLocal(filepath.Base(target)) {
		return ClipboardPNGSave{}, errors.New("invalid PNG destination")
	}
	dst, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return ClipboardPNGSave{}, errors.New("could not open the selected PNG folder")
	}
	defer dst.Close()
	name := filepath.Base(target)
	if _, err := dst.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return ClipboardPNGSave{}, errors.New("choose a new PNG filename; existing files are never replaced")
	}
	stage := ".device-share-" + rand.Text()
	f, err := dst.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ClipboardPNGSave{}, errors.New("could not prepare the PNG destination")
	}
	defer dst.Remove(stage)
	defer f.Close()
	var reply desktopClipboardPNGReply
	fields := map[string]any{"peer": peer, "target_fingerprint": pin, "accept_png": true}
	limit := base64.StdEncoding.EncodedLen(desktopClipboardPNGMax) + 1024
	if err := a.call(ctx, http.MethodPost, "clipboard/pull", fields, &reply, requestOptions{timeout: 16 * time.Second, replyLimit: limit}); err != nil {
		return ClipboardPNGSave{}, err
	}
	if reply.FileRef != nil || reply.FileRequest != nil {
		return ClipboardPNGSave{}, errors.New("unsupported clipboard offer")
	}
	if reply.Format != "png" {
		if len(reply.PNG) != 0 || reply.Width != 0 || reply.Height != 0 || !reply.typedClipboardMetadata.verify(reply.Text) {
			return ClipboardPNGSave{}, errors.New("invalid clipboard text offer")
		}
		format := reply.Format
		if format == "" {
			format = "text"
		}
		return ClipboardPNGSave{Preview: &ClipboardPreview{Format: format, Text: reply.Text}}, nil
	}
	if !reply.verifiedPNG() {
		return ClipboardPNGSave{}, errors.New("offered PNG failed verification")
	}
	if _, err := f.Write(reply.PNG); err != nil || f.Sync() != nil || f.Close() != nil || ctx.Err() != nil {
		return ClipboardPNGSave{}, errors.New("could not save the verified PNG")
	}
	if err := dst.Link(stage, name); err != nil {
		return ClipboardPNGSave{}, errors.New("could not publish the PNG without replacing an existing file")
	}
	return ClipboardPNGSave{Saved: true}, nil
}
