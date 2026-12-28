package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Where releases are downloaded from. The file names are fixed here; an app
// says only which version it wants.
var releaseDownloadURL = "https://github.com/moneytosms/MeDrop/releases/download"

const (
	updatesDirName = "updates"
	updateMaxSize  = 512 << 20
	updateStall    = 60 * time.Second
)

// updateState is the one download that may run at a time.
type updateState struct {
	mu   sync.Mutex
	view updateView
}

// updateView is what an app shows. Path is set once the file was checked.
type updateView struct {
	State   string `json:"state"` // "", "downloading", "ready" or "failed"
	Version string `json:"version,omitempty"`
	Percent int    `json:"percent,omitempty"`
	Path    string `json:"path,omitempty"`
}

// updateAsset is the release file that updates this platform, or "".
func updateAsset(goos, goarch string) string {
	switch goos + "/" + goarch {
	case "android/arm64", "android/arm":
		return "MeDrop-android.apk"
	case "darwin/arm64":
		return "MeDrop-mac-arm64.zip"
	case "darwin/amd64":
		return "MeDrop-mac-intel.zip"
	case "windows/amd64", "windows/arm64":
		return "MeDrop-windows-x64-setup.exe"
	case "linux/arm64":
		return "MeDrop-linux-arm64.AppImage"
	case "linux/amd64":
		return "MeDrop-linux-x64.AppImage"
	}
	return ""
}

// sweepUpdates removes an installer that was used or left over.
func (d *daemon) sweepUpdates() { _ = os.RemoveAll(filepath.Join(d.dir, updatesDirName)) }

func (d *daemon) controlUpdateDownload(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u := &d.update
	if r.Method == http.MethodPost {
		var req struct {
			Version string `json:"version"`
		}
		if !decode(w, r, &req) {
			return
		}
		parts, ok := versionParts(req.Version)
		asset := updateAsset(runtime.GOOS, runtime.GOARCH)
		if !ok || asset == "" {
			http.Error(w, "no update for this device", http.StatusBadRequest)
			return
		}
		version := fmt.Sprintf("%d.%d.%d", parts[0], parts[1], parts[2])
		u.mu.Lock()
		if u.view.State != "downloading" {
			u.view = updateView{State: "downloading", Version: version}
			d.background.Add(1)
			go func() {
				defer d.background.Done()
				path, err := d.downloadUpdate(d.runCtx, version, asset)
				u.mu.Lock()
				defer u.mu.Unlock()
				if err != nil {
					u.view = updateView{State: "failed", Version: version}
					return
				}
				u.view = updateView{State: "ready", Version: version, Percent: 100, Path: path}
			}()
		}
		u.mu.Unlock()
	}
	u.mu.Lock()
	view := u.view
	u.mu.Unlock()
	emit(w, view)
}

// downloadUpdate fetches one release file and keeps it only if it matches the
// release's own list of checksums.
func (d *daemon) downloadUpdate(ctx context.Context, version, asset string) (path string, err error) {
	d.sweepUpdates()
	dir := filepath.Join(d.dir, updatesDirName)
	if err := os.Mkdir(dir, 0700); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			d.sweepUpdates()
		}
	}()
	base := releaseDownloadURL + "/v" + version + "/"
	var sums strings.Builder
	if _, err := fetchRelease(ctx, base+"SHA256SUMS", &sums, 64<<10, nil); err != nil {
		return "", err
	}
	want, err := listedSum(sums.String(), asset)
	if err != nil {
		return "", err
	}
	path = filepath.Join(dir, asset)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, err = fetchRelease(ctx, base+asset, io.MultiWriter(f, hash), updateMaxSize, func(percent int) {
		d.update.mu.Lock()
		d.update.view.Percent = percent
		d.update.mu.Unlock()
	})
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil && hex.EncodeToString(hash.Sum(nil)) != want {
		err = errors.New("the download does not match its checksum")
	}
	if err != nil {
		return "", err
	}
	return path, nil
}

// listedSum finds the single checksum of one file in SHA256SUMS.
func listedSum(sums, name string) (string, error) {
	found := ""
	for line := range strings.Lines(sums) {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != name {
			continue
		}
		sum := strings.ToLower(fields[0])
		if raw, err := hex.DecodeString(sum); err != nil || len(raw) != sha256.Size || found != "" {
			return "", errors.New("unclear checksum")
		}
		found = sum
	}
	if found == "" {
		return "", errors.New("no checksum")
	}
	return found, nil
}

// fetchRelease copies one release file to w. It gives up when nothing arrives
// for a while, not after a fixed time: phones can be slow.
func fetchRelease(ctx context.Context, url string, w io.Writer, limit int64, progress func(int)) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stalled := time.AfterFunc(updateStall, cancel)
	defer stalled.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "MeDrop")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength > limit {
		return 0, errors.New("release file unavailable")
	}
	buf := make([]byte, 128<<10)
	var got int64
	for {
		n, err := res.Body.Read(buf)
		if n > 0 {
			stalled.Reset(updateStall)
			if got += int64(n); got > limit {
				return got, errors.New("release file too large")
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return got, err
			}
			if progress != nil && res.ContentLength > 0 {
				progress(int(got * 100 / res.ContentLength))
			}
		}
		if err == io.EOF {
			return got, nil
		}
		if err != nil {
			return got, err
		}
	}
}
