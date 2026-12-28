package main

import (
	"context"
	"net/http"
	"regexp"
	"runtime"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

var releaseNumber = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)

// NewerVersion is the version of a release above this app's, or "".
func (a *App) NewerVersion() (string, error) {
	var reply struct {
		Version string `json:"version"`
	}
	err := a.request(context.Background(), http.MethodPost, "update", map[string]string{"current": desktopVersion}, &reply)
	if err != nil || !releaseNumber.MatchString(reply.Version) {
		return "", err
	}
	return reply.Version, nil
}

// downloadURL is built here, never taken from a reply.
func downloadURL(goos, goarch string) string {
	const latest = "https://github.com/moneytosms/MeDrop/releases/latest"
	switch {
	case goos == "darwin" && goarch == "arm64":
		return latest + "/download/MeDrop-mac-arm64.dmg"
	case goos == "darwin":
		return latest + "/download/MeDrop-mac-intel.dmg"
	case goos == "windows":
		return latest + "/download/MeDrop-windows-x64-setup.exe"
	}
	return latest // Linux has several ways to install.
}

// DownloadUpdate opens the installer's download in the browser.
func (a *App) DownloadUpdate() {
	wailsruntime.BrowserOpenURL(a.ctx, downloadURL(runtime.GOOS, runtime.GOARCH))
}
