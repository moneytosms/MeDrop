package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const pngReviewTTL = 60 * time.Second

type ClipboardPNGReview struct {
	Key     string    `json:"key"`
	Width   int       `json:"width"`
	Height  int       `json:"height"`
	Size    int       `json:"size"`
	Expires time.Time `json:"expires"`
}

type stagedPNGReview struct {
	summary   ClipboardPNGReview
	peer, pin string
	payload   []byte
	timer     *time.Timer
}

func (a *App) pngReviewAllowed(ctx context.Context, peer, pin string) bool {
	var peers []struct {
		Name        string              `json:"name"`
		Fingerprint string              `json:"fingerprint"`
		Permissions *ReceivePermissions `json:"permissions"`
	}
	if a.call(ctx, http.MethodGet, "peers", nil, &peers, requestOptions{timeout: 4 * time.Second, replyLimit: 256 << 10}) != nil {
		return false
	}
	for _, p := range peers {
		if p.Name == peer {
			return p.Fingerprint == pin && (p.Permissions == nil || p.Permissions.Clipboard)
		}
	}
	return false
}

func (a *App) discardPNGReviewLocked() {
	if s := a.pngReview; s != nil {
		if s.timer != nil {
			s.timer.Stop()
		}
		clear(s.payload)
		a.pngReview = nil
	}
}

func (a *App) DiscardClipboardPNGReview(key string) {
	a.pngReviewMu.Lock()
	defer a.pngReviewMu.Unlock()
	if s := a.pngReview; s != nil && s.summary.Key == key {
		a.discardPNGReviewLocked()
	}
}

func (a *App) ReviewClipboardPNG(peer, pin string) (ClipboardPNGReview, error) {
	return a.reviewClipboardPNG(a.ctx, peer, pin)
}

func (a *App) reviewClipboardPNG(ctx context.Context, peer, pin string) (ClipboardPNGReview, error) {
	var zero ClipboardPNGReview
	unavailable := errors.New("could not verify an offered PNG; no export file was saved")
	if peer == "" || !validBookPin(pin) || !a.pngSaveMu.TryLock() {
		return zero, unavailable
	}
	defer a.pngSaveMu.Unlock()
	a.pngReviewMu.Lock()
	a.discardPNGReviewLocked()
	a.pngReviewMu.Unlock()
	if !a.pngReviewAllowed(ctx, peer, pin) {
		return zero, unavailable
	}
	var reply desktopClipboardPNGReply
	limit := base64.StdEncoding.EncodedLen(desktopClipboardPNGMax) + 1024
	if a.call(ctx, http.MethodPost, "clipboard/pull", map[string]any{"peer": peer, "target_fingerprint": pin, "accept_png": true}, &reply, requestOptions{timeout: 16 * time.Second, replyLimit: limit}) != nil ||
		reply.FileRef != nil || reply.FileRequest != nil || !reply.verifiedPNG() || !a.pngReviewAllowed(ctx, peer, pin) || ctx.Err() != nil {
		clear(reply.PNG)
		return zero, unavailable
	}
	a.pngReviewMu.Lock()
	defer a.pngReviewMu.Unlock()
	s := &stagedPNGReview{peer: peer, pin: pin, payload: reply.PNG, summary: ClipboardPNGReview{Key: rand.Text(), Width: reply.Width, Height: reply.Height, Size: reply.Size, Expires: time.Now().Add(pngReviewTTL)}}
	a.pngReview = s
	s.timer = time.AfterFunc(pngReviewTTL, func() { a.DiscardClipboardPNGReview(s.summary.Key) })
	return s.summary, nil
}

func (a *App) saveReviewedClipboardPNG(ctx context.Context, key string, choose func() (string, error)) (bool, error) {
	unavailable := errors.New("the verified PNG could not be saved; preview a new offer to try again")
	if !validOfferID(key) || !a.pngSaveMu.TryLock() {
		return false, unavailable
	}
	defer a.pngSaveMu.Unlock()
	a.pngReviewMu.Lock()
	s := a.pngReview
	if s == nil || s.summary.Key != key || !time.Now().Before(s.summary.Expires) {
		a.pngReviewMu.Unlock()
		return false, unavailable
	}
	a.pngReviewMu.Unlock()
	defer a.DiscardClipboardPNGReview(key)
	if !a.pngReviewAllowed(ctx, s.peer, s.pin) {
		return false, unavailable
	}
	target, err := choose()
	if err != nil {
		return false, unavailable
	}
	if target == "" {
		return false, nil
	}
	name := filepath.Base(target)
	if !filepath.IsAbs(target) || !filepath.IsLocal(name) {
		return false, unavailable
	}
	dst, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return false, unavailable
	}
	defer dst.Close()
	if _, err := dst.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return false, errors.New("choose a new PNG filename; existing files are never replaced")
	}
	a.pngReviewMu.Lock()
	if a.pngReview != s || !time.Now().Before(s.summary.Expires) || ctx.Err() != nil {
		a.pngReviewMu.Unlock()
		return false, unavailable
	}
	// Give the writer exclusive buffer ownership; discard can still invalidate
	// the handle during staging without touching the writer's owned bytes.
	payload := s.payload
	s.payload = nil
	a.pngReviewMu.Unlock()
	defer clear(payload)
	stage := ".device-share-" + rand.Text()
	f, err := dst.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, unavailable
	}
	defer dst.Remove(stage)
	defer f.Close()
	if len(payload) != s.summary.Size {
		return false, unavailable
	}
	if _, err := f.Write(payload); err != nil || f.Sync() != nil || f.Close() != nil || !a.pngReviewAllowed(ctx, s.peer, s.pin) {
		return false, unavailable
	}
	a.pngReviewMu.Lock()
	defer a.pngReviewMu.Unlock()
	if a.pngReview != s || !time.Now().Before(s.summary.Expires) || ctx.Err() != nil {
		return false, unavailable
	}
	if dst.Link(stage, name) != nil {
		return false, errors.New("could not save PNG without replacing an existing file")
	}
	return true, nil
}
