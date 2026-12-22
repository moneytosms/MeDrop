package client

import (
	"context"
	"crypto/rand"
	"deviceshare/internal/clipboard"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
)

const checkedRichMetaLimit = 4096

// ErrCheckedRichPNGPreflight means the exact checked offer was not requested.
var ErrCheckedRichPNGPreflight = errors.New("checked PNG destination unavailable")

func validateCheckedRichMeta(m clipboard.RichPendingMeta) bool {
	if !m.Valid(clipboard.MaxPNGBytes) {
		return false
	}
	if m.Format == "file-ref" {
		v, e := fileRefMetadata(ClipboardFileRef{Name: m.Name, SizeBytes: m.SizeBytes})
		return e == nil && v == m.Metadata
	}
	return true
}

func (o *PendingClipboardOffer) postRich(ctx context.Context, expected *clipboard.RichPendingMeta) (clipboard.RichPendingResponse, bool) {
	var out clipboard.RichPendingResponse
	a := o.attempt
	route := "clipboard/inspect-pending-rich"
	limit := checkedRichMetaLimit
	if expected != nil {
		route = "clipboard/accept-pending-rich"
		if expected.Format == "png" {
			limit += base64.StdEncoding.EncodedLen(expected.Size)
		}
	}
	payload := struct {
		Peer string `json:"peer"`
		Pin  string `json:"target_fingerprint"`
		clipboard.RichPendingRequest
	}{a.peer, a.pin, clipboard.RichPendingRequest{Generation: a.generation, Expected: expected}}
	raw, _, status, e := callWithReplyHeaders(ctx, a.state, http.MethodPost, route, payload, limit, nil)
	if e != nil || status != 200 || !clipboard.DecodeRichPending(raw, &out) || out.Meta == nil || !validateCheckedRichMeta(*out.Meta) {
		return clipboard.RichPendingResponse{}, false
	}
	if expected == nil {
		return out, out.State == "pending" && len(out.PNG) == 0
	}
	if out.State != "accepted" || *out.Meta != *expected {
		return clipboard.RichPendingResponse{}, false
	}
	if expected.Format == "png" {
		return out, clipboard.VerifyPNG(out.PNG, expected.PNGMeta(), clipboard.MaxPNGBytes)
	}
	return out, len(out.PNG) == 0
}

// InspectRich performs a read-only exact-generation metadata check. It never
// falls back to a text pull or consumes a handle. Unknown is not absence.
func (o *PendingClipboardOffer) InspectRich(ctx context.Context) (clipboard.RichPendingMeta, bool) {
	if o == nil || o.attempt == nil || o.attempt.used.Load() {
		return clipboard.RichPendingMeta{}, false
	}
	r, ok := o.postRich(ctx, nil)
	if !ok {
		return clipboard.RichPendingMeta{}, false
	}
	return *r.Meta, true
}

// AcceptRichReference consumes the exact reviewed generation as inert
// metadata only. The shared handle does not permit a second attempt.
func (o *PendingClipboardOffer) AcceptRichReference(ctx context.Context, m clipboard.RichPendingMeta) bool {
	if o == nil || o.attempt == nil || m.Format != "file-ref" || !validateCheckedRichMeta(m) || ctx.Err() != nil || !o.attempt.used.CompareAndSwap(false, true) {
		return false
	}
	_, ok := o.postRich(ctx, &m)
	return ok
}

// SaveRichPNG stages exclusively in the reviewed directory before consuming
// the offer, verifies the exact metadata and publishes with no replacement.
func (o *PendingClipboardOffer) SaveRichPNG(ctx context.Context, m clipboard.RichPendingMeta, destination string) error {
	if o == nil || o.attempt == nil || m.Format != "png" || !validateCheckedRichMeta(m) || ctx.Err() != nil || o.attempt.used.Load() {
		return errors.New("checked offer unavailable")
	}
	target, root, e := openInboxSaveParent(destination)
	if e != nil {
		return ErrCheckedRichPNGPreflight
	}
	defer root.Close()
	base := filepath.Base(target)
	if _, e = root.Lstat(base); !errors.Is(e, os.ErrNotExist) {
		return ErrCheckedRichPNGPreflight
	}
	stage := ".device-share-" + rand.Text()
	f, e := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return ErrCheckedRichPNGPreflight
	}
	defer root.Remove(stage)
	defer f.Close()
	if ctx.Err() != nil || !o.attempt.used.CompareAndSwap(false, true) {
		return errors.New("checked offer unavailable")
	}
	r, ok := o.postRich(ctx, &m)
	if !ok {
		return errors.New("acceptance unconfirmed; offer may have been consumed")
	}
	if _, e = f.Write(r.PNG); e != nil {
		return errors.New("PNG save unconfirmed; offer consumed")
	}
	if e = f.Sync(); e != nil {
		return errors.New("PNG save unconfirmed; offer consumed")
	}
	if e = f.Close(); e != nil {
		return errors.New("PNG save unconfirmed; offer consumed")
	}
	if ctx.Err() != nil || root.Link(stage, base) != nil {
		return errors.New("PNG save unconfirmed; offer consumed")
	}
	return nil
}
