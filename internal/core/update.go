package core

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The engine asks GitHub only when an app asks it to, and sends nothing about
// this device. The apps hold the off switch. This page redirects to the newest
// release; GitHub's API would refuse networks that many people share.
var latestReleaseURL = "https://github.com/moneytosms/MeDrop/releases/latest"

const releaseTagPath = "/releases/tag/"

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
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, latestReleaseURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "MeDrop")
	client := http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if strings.Contains(next.URL.Path, releaseTagPath) || len(via) > 3 {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	to, err := res.Location()
	if err != nil {
		return "", errors.New("release information unavailable")
	}
	_, tag, found := strings.Cut(to.Path, releaseTagPath)
	if !found {
		return "", errors.New("release information unavailable")
	}
	latest, ok := versionParts(tag)
	for i := range latest {
		if ok && latest[i] != have[i] {
			if latest[i] > have[i] {
				return fmt.Sprintf("%d.%d.%d", latest[0], latest[1], latest[2]), nil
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
