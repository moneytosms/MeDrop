package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"deviceshare/internal/clipboard"
)

// PreparedClipboardPNG holds the bounded, validated bytes the user reviewed.
// It is memory-only, single-use and never rereads the path after preparation.
type PreparedClipboardPNG struct {
	mu   sync.Mutex
	data []byte
	meta clipboard.PNGMetadata
}

var errPreparedPNG = errors.New("could not prepare a bounded regular PNG file")

func PrepareClipboardPNG(source string) (*PreparedClipboardPNG, error) {
	abs, err := filepath.Abs(source)
	if err != nil || source == "" || strings.ContainsRune(source, 0) {
		return nil, errPreparedPNG
	}
	if runtime.GOOS == "windows" && strings.HasPrefix(abs, `\\`) {
		return nil, errPreparedPNG
	}
	before, err := os.Lstat(abs)
	if err != nil || !before.Mode().IsRegular() || before.Size() < 1 || before.Size() > clipboard.MaxPNGBytes {
		return nil, errPreparedPNG
	}
	data, err := freezeClipboardPNG(abs, before)
	if err != nil {
		return nil, errPreparedPNG
	}
	meta, err := clipboard.DescribePNG(data, clipboard.MaxPNGBytes)
	if err != nil {
		clear(data)
		return nil, errPreparedPNG
	}
	return &PreparedClipboardPNG{data: data, meta: meta}, nil
}

// Read from an already opened descriptor. Only the reviewed regular inode is
// read; ordinary changes observed during the read fail before review.
func readPreparedPNG(f *os.File, before os.FileInfo) ([]byte, error) {
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !actual.Mode().IsRegular() || !os.SameFile(before, actual) || actual.Size() != before.Size() || !actual.ModTime().Equal(before.ModTime()) {
		return nil, errPreparedPNG
	}
	data, err := io.ReadAll(io.LimitReader(f, clipboard.MaxPNGBytes+1))
	end, statErr := f.Stat()
	if err != nil || statErr != nil || !end.Mode().IsRegular() || !os.SameFile(actual, end) || int64(len(data)) != actual.Size() || end.Size() != actual.Size() || !end.ModTime().Equal(actual.ModTime()) {
		clear(data)
		return nil, errPreparedPNG
	}
	return data, nil
}

func (p *PreparedClipboardPNG) Metadata() (clipboard.PNGMetadata, bool) {
	if p == nil {
		return clipboard.PNGMetadata{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.meta, len(p.data) > 0
}
func (p *PreparedClipboardPNG) Release() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	clear(p.data)
	p.data = nil
}

// OfferPinnedPreparedClipboardPNG uses the reviewed pin and frozen bytes once.
// A lost receipt never permits replay through this object.
func OfferPinnedPreparedClipboardPNG(ctx context.Context, state, peer, pin string, p *PreparedClipboardPNG) (ClipboardPNGOffer, error) {
	var out ClipboardPNGOffer
	key, err := hex.DecodeString(pin)
	if p == nil || peer == "" || err != nil || len(key) != 32 || strings.ToLower(pin) != pin {
		return out, errPreparedPNG
	}
	p.mu.Lock()
	data, meta := p.data, p.meta
	p.data = nil
	p.mu.Unlock()
	if len(data) == 0 {
		return out, errPreparedPNG
	}
	defer clear(data)
	if !clipboard.VerifyPNG(data, meta, clipboard.MaxPNGBytes) {
		return out, errPreparedPNG
	}
	raw, err := Call(ctx, state, "POST", "clipboard/offer-png", map[string]any{"peer": peer, "target_fingerprint": pin, "png": data})
	if err != nil || json.Unmarshal(raw, &out) != nil || out.PNGMetadata != meta || out.OfferID == "" || out.Expires.IsZero() {
		return ClipboardPNGOffer{}, errors.New("PNG offer receipt not confirmed")
	}
	return out, nil
}
