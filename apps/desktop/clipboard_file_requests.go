package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

const desktopApprovedFileLimit = 512 << 20

type DesktopClipboardFileNotice struct {
	ID      string    `json:"id"`
	Peer    string    `json:"peer"`
	Expires time.Time `json:"expires"`
	FileRef struct {
		Name string `json:"name"`
		Size int64  `json:"size_bytes"`
	} `json:"file_ref"`
}

type DesktopClipboardFileApproval struct {
	Queued bool   `json:"queued"`
	ID     string `json:"transfer_id,omitempty"`
}

func validDesktopNoticeID(id string) bool {
	return len(id) >= 16 && len(id) <= 80 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= '2' && r <= '7')
	})
}

func validDesktopNotice(v DesktopClipboardFileNotice, now time.Time) bool {
	name := v.FileRef.Name
	return validDesktopNoticeID(v.ID) && v.Peer != "" && len(v.Peer) <= 100 && now.Before(v.Expires) &&
		v.FileRef.Size >= 0 && v.FileRef.Size <= desktopApprovedFileLimit && len(name) > 0 && len(name) <= 255 &&
		name != "." && name != ".." && !strings.ContainsAny(name, "/\\") &&
		!strings.ContainsFunc(v.Peer+name, func(r rune) bool {
			return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)
		})
}

// ClipboardFileRequests lists notices, never local paths or peer credentials.
func (a *App) ClipboardFileRequests() ([]DesktopClipboardFileNotice, error) {
	return a.clipboardFileRequests(context.Background())
}

func (a *App) clipboardFileRequests(ctx context.Context) ([]DesktopClipboardFileNotice, error) {
	rows := []DesktopClipboardFileNotice{}
	if err := a.request(ctx, http.MethodGet, "clipboard/file-requests", nil, &rows); err != nil || len(rows) > 64 {
		return nil, errors.New("clipboard file requests are unavailable")
	}
	now := time.Now()
	out := []DesktopClipboardFileNotice{}
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.ID] {
			return nil, errors.New("clipboard file requests are unavailable")
		}
		seen[row.ID] = true
		if validDesktopNotice(row, now) {
			out = append(out, row)
		}
	}
	return out, nil
}

func (a *App) approvalNotice(ctx context.Context, id string) (DesktopClipboardFileNotice, error) {
	rows, err := a.clipboardFileRequests(ctx)
	if err != nil {
		return DesktopClipboardFileNotice{}, err
	}
	for _, row := range rows {
		if row.ID == id {
			return row, nil
		}
	}
	return DesktopClipboardFileNotice{}, errors.New("file request is no longer available")
}

// File identities returned by f.Stat are handle-backed on Windows. Path
// Lstat information may lazily resolve the current path when SameFile is
// called, so never use it as the reviewed identity across a native dialog.
func sameSelectedFile(before, after os.FileInfo) bool {
	return before != nil && after != nil && before.Mode().IsRegular() && after.Mode().IsRegular() &&
		os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

func openedSelection(path string) (*os.File, os.FileInfo, error) {
	fail := errors.New("choose an unchanged regular local file")
	pathInfo, err := os.Lstat(path)
	if err != nil || !pathInfo.Mode().IsRegular() {
		return nil, nil, fail
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fail
	}
	actual, err := f.Stat()
	pathInfo, pathErr := os.Lstat(path)
	if err != nil || pathErr != nil || !pathInfo.Mode().IsRegular() || !actual.Mode().IsRegular() ||
		actual.Size() != pathInfo.Size() || !actual.ModTime().Equal(pathInfo.ModTime()) {
		f.Close()
		return nil, nil, fail
	}
	return f, actual, nil
}

type selectionReader struct {
	ctx context.Context
	r   io.Reader
}

func (r selectionReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Copy exactly the reviewed length, verify the final descriptor identity,
// and hash the actual bytes. A snapshot destination is optional; no selected
// content is written to temporary storage before the user confirms.
func hashSelection(ctx context.Context, f *os.File, info os.FileInfo, dst io.Writer) ([32]byte, error) {
	var digest [32]byte
	hash := sha256.New()
	if dst == nil {
		dst = io.Discard
	}
	n, err := io.Copy(io.MultiWriter(hash, dst), io.LimitReader(selectionReader{ctx, f}, info.Size()+1))
	after, statErr := f.Stat()
	if err != nil || statErr != nil || n != info.Size() || !sameSelectedFile(info, after) || ctx.Err() != nil {
		return digest, errors.New("selected file changed; choose it again")
	}
	copy(digest[:], hash.Sum(nil))
	return digest, nil
}

// The native picker, not the WebView or remote peer, supplies the path.
func (a *App) approveClipboardFileRequest(ctx context.Context, id string, choose func() (string, error), confirm func(DesktopClipboardFileNotice) (bool, error)) (DesktopClipboardFileApproval, error) {
	empty := DesktopClipboardFileApproval{}
	if !validDesktopNoticeID(id) {
		return empty, errors.New("file request is no longer available")
	}
	if !a.approvalMu.TryLock() {
		return empty, errors.New("another file request is already open")
	}
	defer a.approvalMu.Unlock()
	notice, err := a.approvalNotice(ctx, id)
	if err != nil {
		return empty, err
	}
	path, err := choose()
	if err != nil {
		return empty, errors.New("could not open the local file picker")
	}
	if path == "" {
		return empty, nil
	}
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || filepath.Base(path) != notice.FileRef.Name {
		return empty, errors.New("choose a matching local file")
	}
	reqCtx, cancel := context.WithDeadline(ctx, notice.Expires)
	defer cancel()
	f, before, err := openedSelection(path)
	if err != nil {
		return empty, errors.New("choose a matching regular local file")
	}
	if before.Size() != notice.FileRef.Size {
		f.Close()
		return empty, errors.New("choose a matching regular local file")
	}
	reviewed, err := hashSelection(reqCtx, f, before, nil)
	f.Close()
	if err != nil {
		return empty, err
	}
	yes, err := confirm(notice)
	if err != nil {
		return empty, errors.New("could not confirm this request")
	}
	if !yes {
		return empty, nil
	}
	currentNotice, err := a.approvalNotice(ctx, id)
	if err != nil || currentNotice != notice {
		return empty, errors.New("file request changed; reload before trying again")
	}
	f, actual, err := openedSelection(path)
	if err != nil {
		return empty, errors.New("selected file changed; choose it again")
	}
	defer f.Close()
	if !sameSelectedFile(before, actual) {
		return empty, errors.New("selected file changed; choose it again")
	}
	// Snapshot into a private temporary file after approval. Only verified
	// bytes go to the daemon, even if the original changes during streaming.
	// os.CreateTemp uses 0600 on Unix; cleanup on every normal return.
	snapshot, err := os.CreateTemp("", "device-share-approved-*")
	if err != nil {
		return empty, errors.New("could not prepare the approved file")
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	digest, err := hashSelection(reqCtx, f, actual, snapshot)
	if err != nil || digest != reviewed {
		return empty, errors.New("selected file changed; choose it again")
	}
	current, currentInfo, err := openedSelection(path)
	if err != nil {
		return empty, errors.New("selected file changed; choose it again")
	}
	current.Close()
	if !sameSelectedFile(before, currentInfo) {
		return empty, errors.New("selected file changed; choose it again")
	}
	if _, err := snapshot.Seek(0, io.SeekStart); err != nil {
		return empty, errors.New("could not prepare the approved file")
	}
	var body io.Reader = http.NoBody
	if actual.Size() != 0 {
		body = io.LimitReader(snapshot, actual.Size())
	}
	transfer, err := a.uploadApprovedFile(reqCtx, id, body, actual.Size())
	if err != nil {
		return empty, err
	}
	return DesktopClipboardFileApproval{Queued: true, ID: transfer}, nil
}

func (a *App) uploadApprovedFile(ctx context.Context, id string, body io.Reader, bytes int64) (string, error) {
	fail := errors.New("could not confirm queuing; check the queue before retrying")
	addr, token, err := a.loopbackControl()
	if err != nil {
		return "", fail
	}
	q := url.Values{"id": {id}}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+addr+"/v1/clipboard/file-requests/approve?"+q.Encode(), body)
	if err != nil {
		return "", fail
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/octet-stream")
	r.ContentLength = bytes
	t := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second}
	defer t.CloseIdleConnections()
	c := http.Client{Transport: t, Timeout: 16 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(r)
	if err != nil {
		return "", fail
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		return "", fail
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1025))
	var reply struct {
		ID string `json:"transfer_id"`
	}
	if err != nil || len(raw) > 1024 || json.Unmarshal(raw, &reply) != nil || len(reply.ID) != 64 {
		return "", fail
	}
	if _, err := hex.DecodeString(reply.ID); err != nil {
		return "", fail
	}
	return reply.ID, nil
}
