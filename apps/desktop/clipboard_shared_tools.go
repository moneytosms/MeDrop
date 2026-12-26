package main

// Linux has no clipboard a program without a window can rely on, so this uses
// the usual tools: wl-clipboard on Wayland, xclip on X11. Nothing here is
// specific to Linux, so any system can test it.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

type clipRunner func(stdin []byte, limit int, name string, args ...string) ([]byte, error)

var errClipTooLarge = errors.New("too large")

func runClipTool(stdin []byte, limit int, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	if stdin != nil {
		// The writing tools stay behind to serve the clipboard, so their
		// output must not be a pipe that is waited on.
		cmd.Stdin = bytes.NewReader(stdin)
		return nil, cmd.Run()
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out, err := io.ReadAll(io.LimitReader(pipe, int64(limit)+1))
	if len(out) > limit {
		cancel()
		_ = cmd.Wait()
		return nil, errClipTooLarge
	}
	if waitErr := cmd.Wait(); err == nil {
		err = waitErr
	}
	return out, err
}

type toolClipboard struct {
	wayland  bool
	run      clipRunner
	count    atomic.Uint64
	lastSeen [32]byte // X11 only
	stop     func()
	isLocked func() bool
}

func (t *toolClipboard) types() []string {
	var out []byte
	if t.wayland {
		out, _ = t.run(nil, 64<<10, "wl-paste", "--list-types")
	} else {
		out, _ = t.run(nil, 64<<10, "xclip", "-selection", "clipboard", "-o", "-t", "TARGETS")
	}
	return strings.Fields(string(out))
}

func (t *toolClipboard) fetch(kind string, limit int) ([]byte, error) {
	if t.wayland {
		return t.run(nil, limit, "wl-paste", "--no-newline", "--type", kind)
	}
	return t.run(nil, limit, "xclip", "-selection", "clipboard", "-o", "-t", kind)
}

// Wayland tells us about changes. X11 is asked when the clipboard was last
// taken, or what it holds if the owner cannot say.
func (t *toolClipboard) changes() uint64 {
	if t.wayland {
		return t.count.Load()
	}
	types := t.types()
	stamp, err := t.fetch("TIMESTAMP", 64)
	if err != nil && len(types) > 0 {
		c := t.read()
		stamp = append([]byte(c.kind), c.data...)
	}
	if now := sha256.Sum256(append(stamp, strings.Join(types, " ")...)); now != t.lastSeen {
		t.lastSeen = now
		t.count.Add(1)
	}
	return t.count.Load()
}

var clipTextTypes = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "STRING"}

func (t *toolClipboard) read() clipCopy {
	types := t.types()
	if len(types) == 0 {
		return clipCopy{}
	}
	// KDE's mark for passwords, and copied files.
	if slices.Contains(types, "x-kde-passwordManagerHint") || slices.Contains(types, "x-special/gnome-copied-files") {
		return clipOther
	}
	if slices.Contains(types, "text/uri-list") {
		list, err := t.fetch("text/uri-list", 64<<10)
		if err != nil || bytes.Contains(list, []byte("file:")) {
			return clipOther
		}
	}
	for _, want := range clipTextTypes {
		if slices.Contains(types, want) {
			data, err := t.fetch(want, sharedTextLimit)
			if err != nil || len(data) == 0 {
				return clipOther
			}
			return clipCopy{kind: "text", data: data}
		}
	}
	if slices.Contains(types, "image/png") {
		if data, err := t.fetch("image/png", sharedPictureLimit); err == nil && len(data) > 0 {
			return clipCopy{kind: "picture", data: data}
		}
	}
	return clipOther
}

func (t *toolClipboard) write(c clipCopy) error {
	var err error
	switch {
	case t.wayland && c.kind == "picture":
		_, err = t.run(c.data, 0, "wl-copy", "--type", "image/png")
	case t.wayland:
		_, err = t.run(c.data, 0, "wl-copy", "--type", "text/plain")
	case c.kind == "picture":
		_, err = t.run(c.data, 0, "xclip", "-selection", "clipboard", "-i", "-t", "image/png")
	default:
		_, err = t.run(c.data, 0, "xclip", "-selection", "clipboard", "-i", "-t", "UTF8_STRING")
	}
	return err
}

func (t *toolClipboard) locked() bool { return t.isLocked() }

func (t *toolClipboard) close() {
	if t.stop != nil {
		t.stop()
	}
}
