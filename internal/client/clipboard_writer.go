package client

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ClipboardTextWriter accepts literal text via a fixed local clipboard writer.
// It must never read the clipboard or evaluate the text as a command.
type ClipboardTextWriter func(context.Context, string) error

// The supported writer takes literal text on stdin only. Probe the command
// and the local session socket without opening or reading the clipboard.
func PreflightClipboardTextWriter() (ClipboardTextWriter, error) {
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
