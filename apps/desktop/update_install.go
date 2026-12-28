package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// updateDownload is the engine's answer about the one download it may have.
type updateDownload struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Percent int    `json:"percent"`
	Path    string `json:"path"`
}

// UpdateProgress is what the window shows of it.
type UpdateProgress struct {
	State   string `json:"state"`
	Version string `json:"version"`
	Percent int    `json:"percent"`
}

// CanInstallUpdate reports whether this copy of the app can replace itself.
// Others get the download in the browser.
func (a *App) CanInstallUpdate() bool {
	_, err := updateTarget()
	return err == nil
}

// StartUpdate has the engine download a version and check it.
func (a *App) StartUpdate(version string) error {
	if !releaseNumber.MatchString(version) {
		return errors.New("that is not a version")
	}
	return a.request(context.Background(), http.MethodPost, "update/download", map[string]string{"version": version}, nil)
}

func (a *App) UpdateProgress() (UpdateProgress, error) {
	var view updateDownload
	err := a.request(context.Background(), http.MethodGet, "update/download", nil, &view)
	return UpdateProgress{State: view.State, Version: view.Version, Percent: view.Percent}, err
}

// InstallUpdate puts the checked download in place, then reopens the app.
func (a *App) InstallUpdate() error {
	raw, err := a.fetchHome(context.Background(), "", true)
	if err != nil {
		return err
	}
	if sendingNow(raw) {
		return errors.New("something is still being sent; update when it is done")
	}
	var view updateDownload
	if err := a.request(context.Background(), http.MethodGet, "update/download", nil, &view); err != nil {
		return err
	}
	if view.State != "ready" || !filepath.IsAbs(view.Path) {
		return errors.New("the update is not downloaded yet")
	}
	target, err := updateTarget()
	if err != nil {
		return err
	}
	restart, stage, err := installUpdate(target, view.Path, view.Version)
	if err != nil {
		return err
	}
	// The old engine must not outlive the app it came with.
	stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = a.request(stop, http.MethodPost, "stop", map[string]string{}, nil)
	cancel()
	err = restart.Start()
	if stage != "" {
		_ = os.RemoveAll(stage) // made by installUpdate; holds only the replaced version
	}
	if err != nil {
		return errors.New("MeDrop was updated; quit it and open it again")
	}
	a.Quit()
	return nil
}

func sendingNow(home json.RawMessage) bool {
	var view struct {
		Sending []struct {
			State string `json:"state"`
		} `json:"sending"`
	}
	if json.Unmarshal(home, &view) != nil {
		return false
	}
	for _, s := range view.Sending {
		if s.State == "sending" {
			return true
		}
	}
	return false
}

// updateTarget is what an update replaces: the app bundle, the AppImage, or
// the folder the Windows installer made. It fails for any other copy.
func updateTarget() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return "", err
	}
	return updateTargetFrom(runtime.GOOS, exe, os.Getenv("APPIMAGE"), os.Getenv("APPDIR"))
}

func updateTargetFrom(goos, exe, appImage, appDir string) (string, error) {
	unsupported := errors.New("this copy of MeDrop cannot update itself")
	switch goos {
	case "darwin":
		app := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
		// A disk image, or the copy macOS runs a fresh download from, is not the app.
		if filepath.Base(app) != "MeDrop.app" || strings.HasPrefix(app, "/Volumes/") ||
			strings.Contains(app, "/AppTranslocation/") || !canWriteIn(filepath.Dir(app)) {
			return "", unsupported
		}
		return app, nil
	case "linux":
		image := appRestartExecutableFrom(goos, exe, appImage, appDir)
		if image == exe || !canWriteIn(filepath.Dir(image)) {
			return "", unsupported
		}
		return image, nil
	case "windows":
		dir := filepath.Dir(exe)
		if info, err := os.Lstat(filepath.Join(dir, "uninstall.exe")); err != nil || !info.Mode().IsRegular() {
			return "", unsupported
		}
		return dir, nil
	}
	return "", unsupported
}

func canWriteIn(dir string) bool {
	probe, err := os.MkdirTemp(dir, ".medrop-update-")
	if err != nil {
		return false
	}
	return os.Remove(probe) == nil
}

// installUpdate replaces target. It returns the command that opens the new
// version once this process is gone, and a folder to remove, if it made one.
func installUpdate(target, download, version string) (*exec.Cmd, string, error) {
	switch runtime.GOOS {
	case "darwin":
		return installMacUpdate(target, download, version)
	case "linux":
		restart, err := installAppImage(target, download)
		return restart, "", err
	case "windows":
		// The installer waits until this app is closed and opens it at the end.
		return exec.Command(download), "", nil
	}
	return nil, "", errors.New("this copy of MeDrop cannot update itself")
}

// waitThen runs a program after this process has ended.
func waitThen(program, argument string) *exec.Cmd {
	const wait = `while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; unset APPIMAGE APPDIR ARGV0 OWD; shift; exec "$@"`
	args := []string{"-c", wait, "medrop-update", strconv.Itoa(os.Getpid()), program}
	if argument != "" {
		args = append(args, argument)
	}
	return exec.Command("/bin/sh", args...)
}

func installMacUpdate(app, zip, version string) (*exec.Cmd, string, error) {
	stage, err := os.MkdirTemp(filepath.Dir(app), ".medrop-update-")
	if err != nil {
		return nil, "", errors.New("could not write next to MeDrop")
	}
	fresh, keep := filepath.Join(stage, "MeDrop.app"), filepath.Join(stage, "old.app")
	if err = exec.Command("/usr/bin/ditto", "-x", "-k", zip, stage).Run(); err != nil {
		err = errors.New("could not unpack the update")
	} else if err = checkMacApp(fresh, version); err == nil {
		err = swapIn(app, fresh, keep)
	}
	if err != nil {
		// Unless the only copy of the old app is in there.
		if _, lost := os.Lstat(keep); lost != nil {
			_ = os.RemoveAll(stage)
		}
		return nil, "", err
	}
	return waitThen("/usr/bin/open", app), stage, nil
}

// checkMacApp refuses anything but a whole MeDrop of the expected version.
func checkMacApp(app, version string) error {
	if !regularDir(app) {
		return errors.New("the update has no MeDrop in it")
	}
	if exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", app).Run() != nil {
		return errors.New("the update is damaged")
	}
	plist := filepath.Join(app, "Contents", "Info.plist")
	for key, want := range map[string]string{"CFBundleIdentifier": "dev.deviceshare.desktop", "CFBundleShortVersionString": version} {
		got, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", plist).Output()
		if err != nil || strings.TrimSpace(string(got)) != want {
			return errors.New("the update is not the expected MeDrop")
		}
	}
	return nil
}

// swapIn moves the old one aside to keep and the new one into its place, and
// puts the old one back if that fails.
func swapIn(target, fresh, keep string) error {
	if err := os.Rename(target, keep); err != nil {
		return errors.New("could not replace MeDrop; nothing was changed")
	}
	if err := os.Rename(fresh, target); err != nil {
		if os.Rename(keep, target) != nil {
			return errors.New("could not put MeDrop back; the old copy is in " + keep)
		}
		return errors.New("could not replace MeDrop; the previous version is back")
	}
	return nil
}

func installAppImage(image, download string) (*exec.Cmd, error) {
	raw, err := os.ReadFile(download)
	if err != nil {
		return nil, errors.New("could not read the update")
	}
	if !strings.HasPrefix(string(raw[:min(len(raw), 4)]), "\x7fELF") {
		return nil, errors.New("the update is damaged")
	}
	fresh, err := os.CreateTemp(filepath.Dir(image), ".medrop-update-")
	if err != nil {
		return nil, errors.New("could not write next to MeDrop")
	}
	defer os.Remove(fresh.Name()) // already moved when it worked
	_, err = fresh.Write(raw)
	if err == nil {
		err = fresh.Chmod(0755)
	}
	if err == nil {
		err = fresh.Sync()
	}
	if e := fresh.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(fresh.Name(), image)
	}
	if err != nil {
		return nil, errors.New("could not replace MeDrop; nothing was changed")
	}
	return waitThen(image, ""), nil
}
