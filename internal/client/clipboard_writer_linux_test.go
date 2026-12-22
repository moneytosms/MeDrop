package client

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Use only a private socket and a fixed synthetic writer, never an actual
// Wayland server or clipboard. Some sandboxed test hosts forbid AF_UNIX.
func TestPreflightClipboardWriterUsesOnlyPinnedSocketAndStdin(t *testing.T) {
	for _, k := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		t.Setenv(k, "")
	}
	if runtime.GOOS != "linux" {
		t.Skip("Linux Wayland only")
	}
	dir, err := os.MkdirTemp("", "checked-copy-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	display := filepath.Join(dir, "socket")
	listener, err := net.Listen("unix", display)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skip("private Unix socket creation is not available on this host")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	path := filepath.Join(dir, "wl-copy")
	ledger := filepath.Join(dir, "written")
	// The shell is only a synthetic executable local to the test. The
	// production writer invokes an absolute binary with fixed argv, no shell.
	script := "#!/bin/sh\n[ \"$#\" = 2 ] && [ \"$1\" = --type ] && [ \"$2\" = text/plain\\;charset=utf-8 ] && [ \"$WAYLAND_DISPLAY\" = \"$FIXTURE_DISPLAY\" ] && [ -z \"${WAYLAND_SOCKET+x}\" ] || exit 9\nexec /bin/cat > \"$FIXTURE_LEDGER\"\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("WAYLAND_DISPLAY", "socket")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("WAYLAND_SOCKET", "123")
	t.Setenv("FIXTURE_DISPLAY", display)
	t.Setenv("FIXTURE_LEDGER", ledger)
	write, err := PreflightClipboardTextWriter()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatal("preflight invoked the writer")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	const payload = "<b>literal</b>\x1b[2J"
	if err := write(ctx, payload); err != nil {
		t.Fatal("synthetic writer failed")
	}
	got, err := os.ReadFile(ledger)
	if err != nil || string(got) != payload {
		t.Fatal("literal payload did not survive stdin")
	}
	t.Setenv("WAYLAND_DISPLAY", "missing")
	if w, err := PreflightClipboardTextWriter(); w != nil || err == nil || strings.Contains(err.Error(), payload) {
		t.Fatal("missing socket was accepted")
	}
}

func TestX11ClipboardWriterPinnedLocalSocketAndLiteralStdin(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "X7")
	l, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		t.Skip("private Unix socket unavailable")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ledger := filepath.Join(dir, "written")
	shim := filepath.Join(dir, "xclip")
	script := "#!/bin/sh\n[ \"$#\" = 6 ] && [ \"$1\" = -selection ] && [ \"$2\" = clipboard ] && [ \"$3\" = -target ] && [ \"$4\" = UTF8_STRING ] && [ \"$5\" = -in ] && [ \"$6\" = -silent ] && [ \"$DISPLAY\" = :7.0 ] && [ -z \"${WAYLAND_SOCKET+x}\" ] || exit 9\nexec /bin/cat > \"$FIXTURE_LEDGER\"\n"
	if err := os.WriteFile(shim, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DISPLAY", "localhost:10.0")
	t.Setenv("WAYLAND_SOCKET", "123")
	t.Setenv("FIXTURE_LEDGER", ledger)
	writer, err := preflightX11ClipboardWriter(":7.0", dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatal("preflight invoked writer")
	}
	const text = "<b>literal</b>\n\x1b[2J café"
	if err := writer(t.Context(), text); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(ledger)
	if err != nil || string(data) != text {
		t.Fatal("literal text changed")
	}
	for _, display := range []string{"localhost:7", ":07", "unix/:7", ":70000", ":7.01", " :7", ":7.0.0", ":8"} {
		if w, e := preflightX11ClipboardWriter(display, dir); w != nil || e == nil {
			t.Fatalf("accepted unverified display %q", display)
		}
	}
	// Explicit SSH and invalid Wayland never silently fall through to X11.
	t.Setenv("SSH_CONNECTION", "fixture")
	if w, e := PreflightClipboardTextWriter(); w != nil || e == nil {
		t.Fatal("SSH accepted")
	}
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_CLIENT", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("WAYLAND_DISPLAY", "missing")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("DISPLAY", ":7.0")
	if w, e := PreflightClipboardTextWriter(); w != nil || e == nil {
		t.Fatal("failed Wayland preflight used X11")
	}
}
