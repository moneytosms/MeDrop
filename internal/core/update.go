package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The engine asks GitHub only when an app asks it to, and sends nothing about
// this device. The apps hold the off switch.
var latestReleaseURL = "https://api.github.com/repos/moneytosms/MeDrop/releases/latest"

// versionParts reads "1.6.0". Development and preview builds are not versions.
func versionParts(v string) (parts [3]int, ok bool) {
	fields := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(fields) != 3 {
		return parts, false
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

// newerRelease is the latest release's version if it is above current, else "".
func newerRelease(ctx context.Context, current string) (string, error) {
	have, ok := versionParts(current)
	if !ok {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "MeDrop")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var release struct {
		Tag string `json:"tag_name"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&release) != nil {
		return "", errors.New("release information unavailable")
	}
	latest, ok := versionParts(release.Tag)
	for i := range latest {
		if ok && latest[i] != have[i] {
			if latest[i] > have[i] {
				return strings.TrimPrefix(release.Tag, "v"), nil
			}
			break
		}
	}
	return "", nil
}

func (d *daemon) controlUpdate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var req struct {
		Current string `json:"current"`
	}
	if !decode(w, r, &req) {
		return
	}
	version, err := newerRelease(r.Context(), req.Current)
	if err != nil {
		http.Error(w, "could not check for updates", http.StatusBadGateway)
		return
	}
	emit(w, struct {
		Version string `json:"version"`
	}{version})
}
