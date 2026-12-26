package main

// The shared clipboard: while the switch is on, copies made here are reported
// to the engine and copies from the person's other devices are put on the
// system clipboard. Each system has its own file for reading and writing it.

import (
	"context"
	"crypto/sha256"
	"log"
	"net/http"
	"strconv"
	"time"
)

const (
	sharedTextLimit    = 1 << 20
	sharedPictureLimit = 8 << 20
	sharedTick         = 250 * time.Millisecond
)

// clipCopy is what a clipboard holds. kind is "text", "link", "picture",
// "other" (copied, but never shared: files, marked secrets, too large) or
// empty when there is nothing.
type clipCopy struct {
	kind string
	data []byte
}

var clipOther = clipCopy{kind: "other"}

type systemClipboard interface {
	// changes counts changes to the clipboard and is cheap enough to ask a few
	// times a second.
	changes() uint64
	read() clipCopy
	write(clipCopy) error
	locked() bool
	close()
}

// clipboardReady tells why the clipboard cannot be shared on this computer.
// Tests replace it.
var clipboardReady = func() error {
	clip, err := newSystemClipboard()
	if err == nil {
		clip.close()
	}
	return err
}

type sharedIncoming struct {
	On      bool   `json:"on"`
	N       int64  `json:"n"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Picture []byte `json:"picture"`
}

func (a *App) startSharedClipboard() {
	go a.shareClipboard(context.Background(), newSystemClipboard)
}

// shareClipboard waits for the switch and leaves the clipboard alone while it
// is off.
func (a *App) shareClipboard(ctx context.Context, open func() (systemClipboard, error)) {
	reported := false
	for wait := 2 * time.Second; ctx.Err() == nil; {
		var state SharedClipboard
		if a.request(ctx, http.MethodGet, "clipboard/shared", nil, &state) == nil && state.On {
			if clip, err := open(); err != nil {
				if !reported {
					log.Printf("shared clipboard is not available here: %v", err)
					reported = true
				}
				wait = time.Minute
			} else {
				a.runSharedClipboard(ctx, clip)
				clip.close()
				wait = 2 * time.Second
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
	}
}

// runSharedClipboard returns when the switch goes off or the engine is gone.
// Only this goroutine touches the clipboard.
func (a *App) runSharedClipboard(ctx context.Context, clip systemClipboard) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	incoming := make(chan sharedIncoming)
	go a.awaitShared(ctx, cancel, incoming)

	post := func(route string, body any) {
		_ = a.call(ctx, http.MethodPost, "clipboard/shared/"+route, body, nil, requestOptions{timeout: 10 * time.Second})
	}
	// What is already on the clipboard was not copied for sharing.
	seen := clip.changes()
	var put [32]byte // digest of what was received and put there
	locked := clip.locked()
	post("locked", map[string]bool{"locked": locked})
	// local reports a copy made here and says whether there was one.
	local := func() bool {
		if now := clip.locked(); now != locked {
			locked = now
			post("locked", map[string]bool{"locked": locked})
		}
		n := clip.changes()
		if n == seen {
			return false
		}
		seen = n
		c := clip.read()
		if c.kind == "" {
			return false
		}
		if locked {
			c = clipOther
		}
		digest := sha256.Sum256(c.data)
		if len(c.data) > 0 && digest == put {
			return false // the system saying again what was received
		}
		put = [32]byte{}
		switch c.kind {
		case "text", "link":
			post("copy", map[string]any{"kind": "text", "text": string(c.data)})
		case "picture":
			post("copy", map[string]any{"kind": "picture", "picture": c.data})
		default:
			post("copy", map[string]any{"kind": "other"})
		}
		return true
	}
	tick := time.NewTicker(sharedTick)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			local()
		case in := <-incoming:
			if local() {
				continue // copied here just now: that one is newer
			}
			c := clipCopy{kind: in.Kind, data: []byte(in.Text)}
			if in.Kind == "picture" {
				c.data = in.Picture
			}
			digest := sha256.Sum256(c.data)
			if len(c.data) == 0 || digest == put {
				continue
			}
			if err := clip.write(c); err != nil {
				log.Printf("shared clipboard could not be written: %v", err)
				continue
			}
			seen, put = clip.changes(), digest
		}
	}
}

// awaitShared waits on the engine for copies from other devices.
func (a *App) awaitShared(ctx context.Context, stop context.CancelFunc, incoming chan<- sharedIncoming) {
	defer stop()
	for after := int64(-1); ctx.Err() == nil; {
		var out sharedIncoming
		route := "clipboard/shared/next?after=" + strconv.FormatInt(after, 10)
		if a.call(ctx, http.MethodGet, route, nil, &out, requestOptions{timeout: 30 * time.Second, replyLimit: 12 << 20}) != nil || !out.On {
			return
		}
		if after >= 0 && out.N > after && out.Kind != "" {
			select {
			case incoming <- out:
			case <-ctx.Done():
				return
			}
		}
		after = out.N
	}
}
