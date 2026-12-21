package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"deviceshare/internal/client"
)

type receiveClipboardWriter func(context.Context, string) error

func copyReceivedText(ctx context.Context, state string, machine bool, peer string, out io.Writer,
	preflight func() (receiveClipboardWriter, error)) error {
	if machine {
		return errors.New("receive accept --copy does not accept --json")
	}
	if peer == "" {
		return errors.New(receiveUsage)
	}
	write, err := preflight()
	if err != nil {
		return err
	}
	pullCtx, stop := context.WithTimeout(ctx, 12*time.Second)
	defer stop()
	text, err := client.PullClipboardTextForCopy(pullCtx, state, peer)
	if err != nil {
		return err
	}
	writeCtx, stopWrite := context.WithTimeout(ctx, 3*time.Second)
	defer stopWrite()
	if err = write(writeCtx, text); err != nil {
		return errors.New("clipboard write was not confirmed; the one-time offer was already pulled, so check the clipboard or ask for a new offer")
	}
	_, err = fmt.Fprintln(out, "Clipboard writer accepted the received text.")
	return err
}

// The supported writer takes literal text on stdin only. Probe the command
// and the local session socket without opening or reading the clipboard.
func preflightReceiveClipboardWriter() (receiveClipboardWriter, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("receive accept --copy currently requires Linux Wayland")
	}
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		return nil, errors.New("receive accept --copy requires a Wayland session")
	}
	if !filepath.IsAbs(display) {
		runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
		if !filepath.IsAbs(runtimeDir) || filepath.Base(display) != display {
			return nil, errors.New("receive accept --copy could not locate the local Wayland session")
		}
		display = filepath.Join(runtimeDir, display)
	}
	st, err := os.Stat(display)
	if err != nil || st.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("receive accept --copy could not locate the local Wayland session")
	}
	exe, err := exec.LookPath("wl-copy")
	if err != nil || !filepath.IsAbs(exe) {
		return nil, errors.New("receive accept --copy requires wl-copy on PATH")
	}
	// Pin the probed socket name; do not honor a different inherited socket
	// descriptor in the child.
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "WAYLAND_SOCKET=") && !strings.HasPrefix(entry, "WAYLAND_DISPLAY=") {
			env = append(env, entry)
		}
	}
	env = append(env, "WAYLAND_DISPLAY="+display)
	return func(ctx context.Context, text string) error {
		cmd := exec.CommandContext(ctx, exe, "--type", "text/plain;charset=utf-8")
		cmd.Env = env
		cmd.Stdin = strings.NewReader(text)
		cmd.WaitDelay = time.Second
		return cmd.Run()
	}, nil
}
