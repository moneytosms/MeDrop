package main

import (
	"context"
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

type selectedFileStream struct {
	file *os.File
	info os.FileInfo
	left int64
}

func (r *selectedFileStream) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n, err := r.file.Read(p[:min(int64(len(p)), r.left)])
	r.left -= int64(n)
	if r.left == 0 {
		v, e := r.file.Stat()
		if e != nil || !sameSelectedFile(r.info, v) {
			return 0, errors.New("selected file changed during transfer")
		}
	}
	return n, err
}

func sameSelectedFile(before, after os.FileInfo) bool {
	return before != nil && after != nil && after.Mode().IsRegular() &&
		os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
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
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() != notice.FileRef.Size {
		return empty, errors.New("choose a matching regular local file")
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
	current, err := os.Lstat(path)
	if err != nil || !sameSelectedFile(before, current) {
		return empty, errors.New("selected file changed; choose it again")
	}
	f, err := os.Open(path)
	if err != nil {
		return empty, errors.New("could not open the selected file")
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !sameSelectedFile(before, actual) {
		return empty, errors.New("selected file changed; choose it again")
	}
	var body io.Reader = http.NoBody
	if actual.Size() != 0 {
		body = &selectedFileStream{f, actual, actual.Size()}
	}
	reqCtx, cancel := context.WithDeadline(ctx, currentNotice.Expires)
	defer cancel()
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
