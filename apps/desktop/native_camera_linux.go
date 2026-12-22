//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"syscall"
	"time"
)

const nativeQRTool = "/usr/bin/zbarcam"

var nativeQRDisplay = regexp.MustCompile(`^(unix)?:[0-9]+(\.[0-9]+)?$`)

// Require the distro-owned executable and parent paths. Never resolve PATH,
// follow an executable symlink, use a shell or accept a device/path from JS.
func nativeQRAvailable() bool {
	if !nativeQRDisplay.MatchString(os.Getenv("DISPLAY")) {
		return false
	}
	for _, path := range []string{"/", "/usr", "/usr/bin", nativeQRTool} {
		fi, err := os.Lstat(path)
		if err != nil || fi.Mode().Perm()&0022 != 0 || fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != 0 {
			return false
		}
		if path == nativeQRTool {
			if !fi.Mode().IsRegular() || fi.Mode().Perm()&0111 == 0 ||
				fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
				return false
			}
		} else if !fi.IsDir() {
			return false
		}
	}
	return true
}

func runNativeCamera(ctx context.Context) (string, error) {
	if !nativeQRAvailable() {
		return "", errors.New("native scanner unavailable")
	}
	// ZBar v0.23.1+ one-shot raw mode, QR-only, no DBus broadcasts or beeps.
	// Local X11 preview remains visible; no audio or image-file output.
	childCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(childCtx, nativeQRTool, "--quiet", "--oneshot", "--raw", "--nodbus",
		"-Sdisable", "-Sqrcode.enable", "--prescale=640x480", "/dev/video0")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "DISPLAY=" + os.Getenv("DISPLAY")}
	for _, key := range []string{"XAUTHORITY", "HOME"} {
		if value := os.Getenv(key); value != "" {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	// Kill the scanner if the app process itself exits unexpectedly.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = 2 * time.Second
	cmd.Stderr = io.Discard
	out := &boundedNativeQROutput{cancel: cancel}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil || out.overflow {
		return "", errors.New("native scanner did not return one bounded card")
	}
	return out.buffer.String(), nil
}

type boundedNativeQROutput struct {
	buffer   bytes.Buffer
	overflow bool
	cancel   context.CancelFunc
}

func (o *boundedNativeQROutput) Write(p []byte) (int, error) {
	if len(p) > 1024-o.buffer.Len() {
		o.overflow = true
		o.cancel()
		return 0, io.ErrShortWrite
	}
	return o.buffer.Write(p)
}
