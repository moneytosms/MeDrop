//go:build linux

package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

func newSystemClipboard() (systemClipboard, error) {
	t := &toolClipboard{run: runClipTool, isLocked: linuxLocked()}
	need, pkg := []string{"xclip"}, "xclip"
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		t.wayland, need, pkg = true, []string{"wl-paste", "wl-copy"}, "wl-clipboard"
	} else if os.Getenv("DISPLAY") == "" {
		return nil, errors.New("The clipboard needs a desktop session")
	}
	for _, tool := range need {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, errors.New("Install " + pkg + " to share the clipboard")
		}
	}
	if t.wayland {
		stop, err := watchWayland(func() { t.count.Add(1) })
		if err != nil {
			return nil, err
		}
		t.stop = stop
	}
	return t, nil
}

// watchWayland runs wl-paste to hear of changes. It needs the data control
// protocol (KDE, Hyprland, Sway and others, not GNOME); without it a program
// in the background cannot see the clipboard, and wl-paste exits at once.
func watchWayland(changed func()) (func(), error) {
	cmd := exec.Command("wl-paste", "--watch", "echo")
	started, ended := make(chan error, 1), make(chan struct{})
	go func() {
		// The kill on our death is tied to the thread that started it.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(ended)
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
		out, err := cmd.StdoutPipe()
		if err == nil {
			err = cmd.Start()
		}
		started <- err
		if err != nil {
			return
		}
		for lines := bufio.NewScanner(out); lines.Scan(); {
			changed()
		}
		_ = cmd.Wait()
	}()
	if err := <-started; err != nil {
		return nil, err
	}
	select {
	case <-ended:
		return nil, errors.New("This desktop does not let apps share the clipboard")
	case <-time.After(500 * time.Millisecond):
	}
	return func() { _ = cmd.Process.Kill(); <-ended }, nil
}

var screenLockers = []string{"hyprlock", "swaylock", "gtklock", "waylock", "i3lock"}

// linuxLocked looks for a known screen locker, then asks the session manager.
// Desktops that report neither are treated as unlocked.
func linuxLocked() func() bool {
	var asked time.Time
	var locked bool
	return func() bool {
		if time.Since(asked) < time.Second {
			return locked
		}
		asked, locked = time.Now(), false
		names, _ := filepath.Glob("/proc/[0-9]*/comm")
		for _, path := range names {
			if raw, err := os.ReadFile(path); err == nil && slices.Contains(screenLockers, strings.TrimSpace(string(raw))) {
				locked = true
				return true
			}
		}
		if id := os.Getenv("XDG_SESSION_ID"); id != "" {
			out, err := runClipTool(nil, 64, "loginctl", "show-session", id, "--property=LockedHint", "--value")
			locked = err == nil && strings.TrimSpace(string(out)) == "yes"
		}
		return locked
	}
}
