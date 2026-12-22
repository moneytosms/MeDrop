package client

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/clipboard"
)

// ClipboardTextWriter accepts literal text via a fixed local clipboard writer.
// It must never read the clipboard or evaluate the text as a command.
type ClipboardTextWriter func(context.Context, string) error

// Preflight only an explicit local graphical session, without opening or
// reading the clipboard. External writers use literal stdin, Windows uses
// a typed system-memory write. Never fall back after a selected writer fails.
func PreflightClipboardTextWriter() (ClipboardTextWriter, error) {
	for _, key := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if os.Getenv(key) != "" {
			return nil, errors.New("clipboard copy requires a local graphical session")
		}
	}
	if runtime.GOOS != "linux" {
		return preflightNativeClipboardWriter()
	}
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		if os.Getenv("WAYLAND_SOCKET") != "" {
			return nil, errors.New("clipboard copy could not pin a named local Wayland socket")
		}
		return preflightX11ClipboardWriter(os.Getenv("DISPLAY"), "/tmp/.X11-unix")
	}
	display := os.Getenv("WAYLAND_DISPLAY")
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
	return fixedClipboardWriter(exe, []string{"--type", "text/plain;charset=utf-8"}, env), nil
}

// Pin only a local X11 Unix display. SSH/TCP forwarded displays, aliases,
// malformed numbers and absent sockets fail closed. Never try X11 after a
// Wayland preflight or write fails.
func localX11Display(display string) (string, bool) {
	if !strings.HasPrefix(display, ":") {
		return "", false
	}
	n, screen, has := strings.Cut(display[1:], ".")
	d, e := strconv.ParseUint(n, 10, 16)
	if e != nil || strconv.FormatUint(d, 10) != n {
		return "", false
	}
	if has {
		v, err := strconv.ParseUint(screen, 10, 16)
		if err != nil || strconv.FormatUint(v, 10) != screen {
			return "", false
		}
	}
	return "X" + n, true
}
func preflightX11ClipboardWriter(display, socketDir string) (ClipboardTextWriter, error) {
	name, ok := localX11Display(display)
	if !ok {
		return nil, errors.New("clipboard copy requires a local Wayland or X11 session")
	}
	path := filepath.Join(socketDir, name)
	st, e := os.Lstat(path)
	if e != nil || st.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("clipboard copy could not locate the local X11 socket")
	}
	exe, e := exec.LookPath("xclip")
	if e != nil || !filepath.IsAbs(exe) {
		return nil, errors.New("clipboard copy requires xclip on PATH for X11")
	}
	env := make([]string, 0, len(os.Environ())+1)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "DISPLAY=") && !strings.HasPrefix(v, "WAYLAND_DISPLAY=") && !strings.HasPrefix(v, "WAYLAND_SOCKET=") {
			env = append(env, v)
		}
	}
	env = append(env, "DISPLAY="+display)
	// xclip provides the selected UTF8_STRING target from literal stdin only.
	return fixedClipboardWriter(exe, []string{"-selection", "clipboard", "-target", "UTF8_STRING", "-in", "-silent"}, env), nil
}
func validateClipboardWriterText(text string) error {
	_, e := clipboard.Describe("text", text)
	return e
}
func fixedClipboardWriter(exe string, args, env []string) ClipboardTextWriter {
	return func(ctx context.Context, text string) error {
		if err := validateClipboardWriterText(text); err != nil {
			return err
		}
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(text)
		cmd.WaitDelay = time.Second
		return cmd.Run()
	}
}
