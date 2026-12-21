package client

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const approvedFileLimit int64 = 512 << 20

type noticeFileReader struct {
	f     *os.File
	state os.FileInfo
	left  int64
}

func (r *noticeFileReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n, e := r.f.Read(p[:min(int64(len(p)), r.left)])
	r.left -= int64(n)
	if r.left == 0 {
		after, err := r.f.Stat()
		if err != nil || after.Size() != r.state.Size() || !after.ModTime().Equal(r.state.ModTime()) {
			// Withhold the final chunk so the daemon cannot commit a short stream.
			return 0, errors.New("selected file changed")
		}
	}
	return n, e
}

// ApproveClipboardRequestFile opens only the locally selected regular file,
// not any value supplied by the recipient. It sends bytes over authenticated
// loopback; the daemon derives the recipient and name from the current notice.
func ApproveClipboardRequestFile(ctx context.Context, state string, notice ClipboardRequestNotice, source string, before os.FileInfo) (string, error) {
	fail := errors.New("could not confirm the approved file was queued")
	if before == nil || !before.Mode().IsRegular() || before.Size() != notice.FileRef.SizeBytes || before.Size() > approvedFileLimit || filepath.Base(source) != notice.FileRef.Name || !validRequestID(notice.ID) {
		return "", errors.New("choose a matching regular file no larger than 512 MiB")
	}
	if !time.Now().Before(notice.Expires) {
		return "", errors.New("file request expired")
	}
	addr, e := os.ReadFile(filepath.Join(state, "control.addr"))
	if e != nil {
		return "", fail
	}
	endpoint := strings.TrimSpace(string(addr))
	host, _, e := net.SplitHostPort(endpoint)
	ip := net.ParseIP(host)
	if e != nil || ip == nil || !ip.IsLoopback() {
		return "", fail
	}
	token, e := os.ReadFile(filepath.Join(state, "control.token"))
	if e != nil {
		return "", fail
	}
	current, e := os.Lstat(source)
	if e != nil || !current.Mode().IsRegular() || !os.SameFile(current, before) || current.Size() != before.Size() || !current.ModTime().Equal(before.ModTime()) {
		return "", errors.New("the selected file changed; select it again")
	}
	f, e := os.Open(source)
	if e != nil {
		return "", errors.New("could not open the selected file")
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !actual.Mode().IsRegular() || !os.SameFile(actual, before) || actual.Size() != before.Size() || !actual.ModTime().Equal(before.ModTime()) {
		return "", errors.New("the selected file changed; select it again")
	}
	body := http.NoBody
	var reader io.ReadCloser = body
	if actual.Size() > 0 {
		reader = io.NopCloser(&noticeFileReader{f: f, state: actual, left: actual.Size()})
	}
	query := url.Values{"id": {notice.ID}}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+endpoint+"/v1/clipboard/file-requests/approve?"+query.Encode(), reader)
	if e != nil {
		return "", fail
	}
	req.ContentLength = actual.Size()
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	t := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second}
	defer t.CloseIdleConnections()
	c := http.Client{Transport: t, Timeout: 16 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := c.Do(req)
	if e != nil {
		return "", fail
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		return "", fail
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, 1025))
	var receipt struct {
		ID string `json:"transfer_id"`
	}
	if e != nil || len(raw) > 1024 || json.Unmarshal(raw, &receipt) != nil || len(receipt.ID) != 64 {
		return "", fail
	}
	if _, e = hex.DecodeString(receipt.ID); e != nil {
		return "", fail
	}
	return receipt.ID, nil
}
