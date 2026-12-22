package client

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"deviceshare/internal/clipboard"
)

type ClipboardPNGOffer struct {
	OfferID string    `json:"offer_id"`
	Expires time.Time `json:"expires"`
	clipboard.PNGMetadata
}
type ClipboardPNGPull struct {
	Destination string `json:"destination"`
	clipboard.PNGMetadata
}

func clipboardPeerFingerprint(ctx context.Context, state, peer string) (string, error) {
	if peer == "" {
		return "", errors.New("choose a paired device")
	}
	raw, err := Call(ctx, state, "GET", "peers", nil)
	if err != nil {
		return "", err
	}
	var peers []struct {
		Name string `json:"name"`
		Pin  string `json:"fingerprint"`
	}
	if err = json.Unmarshal(raw, &peers); err != nil {
		return "", errors.New("invalid paired device list")
	}
	pin := ""
	for _, p := range peers {
		if p.Name != peer {
			continue
		}
		key, err := hex.DecodeString(p.Pin)
		if err != nil || len(key) != 32 || pin != "" {
			return "", errors.New("invalid paired device fingerprint")
		}
		pin = p.Pin
	}
	if pin == "" {
		return "", errors.New("device is not paired")
	}
	return pin, nil
}

func OfferClipboardPNG(ctx context.Context, state, peer, source string) (ClipboardPNGOffer, error) {
	var offer ClipboardPNGOffer
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return offer, err
	}
	before, err := os.Lstat(source)
	if err != nil {
		return offer, err
	}
	if !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > clipboard.MaxPNGBytes {
		return offer, errors.New("choose a regular PNG file no larger than 8 MiB")
	}
	f, err := os.Open(source)
	if err != nil {
		return offer, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(before, actual) || before.Size() != actual.Size() {
		return offer, errors.New("source file changed")
	}
	data, err := io.ReadAll(io.LimitReader(f, clipboard.MaxPNGBytes+1))
	if err != nil {
		return offer, err
	}
	if int64(len(data)) != actual.Size() {
		return offer, errors.New("source file size changed")
	}
	meta, err := clipboard.DescribePNG(data, clipboard.MaxPNGBytes)
	if err != nil {
		return offer, err
	}
	raw, err := Call(ctx, state, "POST", "clipboard/offer-png", struct {
		Peer string `json:"peer"`
		Pin  string `json:"target_fingerprint"`
		PNG  []byte `json:"png"`
	}{peer, pin, data})
	if err != nil {
		return offer, err
	}
	if err := json.Unmarshal(raw, &offer); err != nil || offer.OfferID == "" || offer.Expires.IsZero() || meta != offer.PNGMetadata {
		return ClipboardPNGOffer{}, errors.New("daemon returned an invalid PNG offer receipt")
	}
	return offer, nil
}

// PullClipboardPNG accepts images in addition to normal clipboard text. Text
// is returned in the original reply shape; it is never written to destination.
func PullClipboardPNG(ctx context.Context, state, peer, destination string) (ClipboardPNGPull, json.RawMessage, error) {
	var saved ClipboardPNGPull
	pin, err := clipboardPeerFingerprint(ctx, state, peer)
	if err != nil {
		return saved, nil, err
	}
	return PullClipboardPNGForPin(ctx, state, peer, pin, destination)
}

var ErrClipboardPNGPreflight = errors.New("PNG destination unavailable; no offer requested")

// PullClipboardPNGForPin accepts the current image or text offer from the
// explicitly reviewed identity. It is not a checked-generation operation.
func PullClipboardPNGForPin(ctx context.Context, state, peer, pin, destination string) (ClipboardPNGPull, json.RawMessage, error) {
	var saved ClipboardPNGPull
	rawPin, e := hex.DecodeString(pin)
	if peer == "" || e != nil || len(rawPin) != 32 {
		return saved, nil, errors.New("invalid reviewed paired identity")
	}
	target, root, err := openInboxSaveParent(destination)
	if err != nil {
		return saved, nil, fmt.Errorf("%w: %v", ErrClipboardPNGPreflight, err)
	}
	defer root.Close()
	base := filepath.Base(target)
	if _, err := root.Lstat(base); err == nil {
		return saved, nil, fmt.Errorf("%w: destination already exists", ErrClipboardPNGPreflight)
	} else if !errors.Is(err, os.ErrNotExist) {
		return saved, nil, fmt.Errorf("%w: %v", ErrClipboardPNGPreflight, err)
	}
	stage := ".device-share-" + rand.Text()
	f, err := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return saved, nil, fmt.Errorf("%w: %v", ErrClipboardPNGPreflight, err)
	}
	defer root.Remove(stage)
	defer f.Close()
	limit := base64.StdEncoding.EncodedLen(clipboard.MaxPNGBytes) + 1024
	raw, err := callWithReplyLimit(ctx, state, "POST", "clipboard/pull", struct {
		Peer      string `json:"peer"`
		Pin       string `json:"target_fingerprint"`
		AcceptPNG bool   `json:"accept_png"`
	}{peer, pin, true}, limit)
	if err != nil {
		return saved, nil, err
	}
	var reply struct {
		clipboard.PNGMetadata
		PNG  []byte `json:"png"`
		Text string `json:"text"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(raw) || !json.Valid(raw) || decoder.Decode(&reply) != nil {
		return saved, nil, errors.New("invalid clipboard reply")
	}
	if reply.Format != "png" {
		meta := clipboard.Metadata{Format: reply.Format, Size: reply.Size, Digest: reply.Digest}
		if len(reply.PNG) != 0 || reply.Width != 0 || reply.Height != 0 || !meta.Verify(reply.Text) {
			return saved, nil, errors.New("invalid clipboard text reply")
		}
		return saved, raw, nil
	}
	if reply.Text != "" || !clipboard.VerifyPNG(reply.PNG, reply.PNGMetadata, clipboard.MaxPNGBytes) {
		return saved, nil, errors.New("clipboard PNG failed verification")
	}
	if _, err := f.Write(reply.PNG); err != nil {
		return saved, nil, err
	}
	if err := f.Sync(); err != nil {
		return saved, nil, err
	}
	if err := f.Close(); err != nil {
		return saved, nil, err
	}
	if err := ctx.Err(); err != nil {
		return saved, nil, err
	}
	if err := root.Link(stage, base); err != nil {
		return saved, nil, fmt.Errorf("could not save the PNG without replacing an existing file: %w", err)
	}
	return ClipboardPNGPull{Destination: target, PNGMetadata: reply.PNGMetadata}, nil, nil
}
