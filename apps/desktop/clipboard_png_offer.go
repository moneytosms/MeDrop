package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

func validPNGSource(before, after os.FileInfo) bool {
	return after != nil && after.Mode().IsRegular() && os.SameFile(before, after) &&
		after.Size() == before.Size() && after.ModTime().Equal(before.ModTime())
}

func (a *App) offerClipboardPNG(ctx context.Context, peer, pin string, choose func() (string, error), confirm func(string, int64) (bool, error)) (*ClipboardOfferReceipt, error) {
	if peer == "" || !validBookPin(pin) {
		return nil, errors.New("select a verified peer")
	}
	if !a.pngOfferMu.TryLock() {
		return nil, errors.New("already preparing a PNG offer")
	}
	defer a.pngOfferMu.Unlock()
	path, err := choose()
	if err != nil {
		return nil, errors.New("could not choose a PNG")
	}
	if path == "" {
		return nil, nil
	}
	if !filepath.IsAbs(path) {
		return nil, errors.New("choose a local PNG file")
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > desktopClipboardPNGMax {
		return nil, errors.New("choose a regular PNG file up to 8 MiB")
	}
	ok, err := confirm(path, before.Size())
	if err != nil {
		return nil, errors.New("could not confirm the PNG offer")
	}
	if !ok {
		return nil, nil
	}
	current, err := os.Lstat(path)
	if err != nil || !validPNGSource(before, current) || ctx.Err() != nil {
		return nil, errors.New("the selected file changed; choose it again")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("could not open the selected PNG")
	}
	defer file.Close()
	current, err = file.Stat()
	if err != nil || !validPNGSource(before, current) {
		return nil, errors.New("the selected file changed; choose it again")
	}
	data, err := io.ReadAll(io.LimitReader(file, before.Size()+1))
	if err != nil || int64(len(data)) != before.Size() {
		return nil, errors.New("could not read the selected PNG")
	}
	current, err = file.Stat()
	if err != nil || !validPNGSource(before, current) || ctx.Err() != nil {
		return nil, errors.New("the selected file changed; choose it again")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("the selected file is not a valid PNG")
	}
	sum := sha256.Sum256(data)
	meta := typedClipboardMetadata{Format: "png", Size: len(data), Digest: hex.EncodeToString(sum[:])}
	if !(desktopClipboardPNGReply{typedClipboardMetadata: meta, PNG: data, Width: cfg.Width, Height: cfg.Height}).verifiedPNG() {
		return nil, errors.New("the selected PNG failed validation")
	}
	fields := map[string]any{"peer": peer, "target_fingerprint": pin, "png": data}
	var reply struct {
		ClipboardOfferReceipt
		typedClipboardMetadata
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	if err := a.call(ctx, http.MethodPost, "clipboard/offer-png", fields, &reply, requestOptions{timeout: 16 * time.Second}); err != nil {
		return nil, err
	}
	if !validOfferID(reply.OfferID) || reply.Expires.IsZero() || reply.typedClipboardMetadata != meta ||
		reply.Width != cfg.Width || reply.Height != cfg.Height {
		return nil, errors.New("daemon did not return a matching PNG offer receipt")
	}
	return &reply.ClipboardOfferReceipt, nil
}
