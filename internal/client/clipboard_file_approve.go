package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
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
	f        *os.File
	state    os.FileInfo
	left     int64
	digest   hash.Hash
	expected [32]byte
}

func (r *noticeFileReader) Read(p []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n, e := r.f.Read(p[:min(int64(len(p)), r.left)])
	r.left -= int64(n)
	_, _ = r.digest.Write(p[:n])
	if r.left == 0 {
		after, err := r.f.Stat()
		if err != nil || after.Size() != r.state.Size() || !after.ModTime().Equal(r.state.ModTime()) || !equalNoticeDigest(r.digest, r.expected) {
			// Withhold the final chunk so the daemon cannot commit a short stream.
			return 0, errors.New("selected file changed")
		}
	}
	return n, e
}

// ReviewedClipboardRequestFile records a stable handle-derived identity and
// exact content digest. A Windows path-derived Lstat may lazily resolve its
// file ID after another file has replaced that path; never retain that value
// as review evidence. No file descriptor or payload is kept across UI review.
type ReviewedClipboardRequestFile struct {
	source string
	info   os.FileInfo
	digest [32]byte
}

func (r *ReviewedClipboardRequestFile) Size() int64    { return r.info.Size() }
func (r *ReviewedClipboardRequestFile) Digest() string { return hex.EncodeToString(r.digest[:]) }
func equalNoticeDigest(h hash.Hash, expected [32]byte) bool {
	var got [32]byte
	copy(got[:], h.Sum(nil))
	return got == expected
}
func sameNoticeFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func digestNoticeFile(ctx context.Context, f *os.File, info os.FileInfo) ([32]byte, error) {
	var out [32]byte
	h := sha256.New()
	buf := make([]byte, 64<<10)
	left := info.Size()
	for left > 0 {
		if e := ctx.Err(); e != nil {
			return out, e
		}
		n, e := io.ReadFull(f, buf[:min(int64(len(buf)), left)])
		if e != nil {
			return out, e
		}
		_, _ = h.Write(buf[:n])
		left -= int64(n)
	}
	after, e := f.Stat()
	if e != nil || !sameNoticeFile(info, after) || ctx.Err() != nil {
		return out, errors.New("the selected file changed")
	}
	copy(out[:], h.Sum(nil))
	return out, nil
}
func openNoticeFile(source string, size int64) (*os.File, os.FileInfo, error) {
	fail := errors.New("choose a matching regular file no larger than 512 MiB")
	if !filepath.IsAbs(source) || filepath.Clean(source) != source || size < 0 || size > approvedFileLimit {
		return nil, nil, fail
	}
	before, e := os.Lstat(source)
	if e != nil || !before.Mode().IsRegular() || before.Size() != size {
		return nil, nil, fail
	}
	f, e := os.Open(source)
	if e != nil {
		return nil, nil, fail
	}
	actual, e := f.Stat()
	current, currentErr := os.Lstat(source)
	if e != nil || currentErr != nil || !sameNoticeFile(actual, current) || !sameNoticeFile(before, actual) {
		f.Close()
		return nil, nil, fail
	}
	return f, actual, nil
}
func PrepareClipboardRequestFile(ctx context.Context, notice ClipboardRequestNotice, source string) (*ReviewedClipboardRequestFile, error) {
	if filepath.Base(source) != notice.FileRef.Name || !validRequestID(notice.ID) || !time.Now().Before(notice.Expires) {
		return nil, errors.New("file request or selection unavailable")
	}
	f, info, e := openNoticeFile(source, notice.FileRef.SizeBytes)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	digest, e := digestNoticeFile(ctx, f, info)
	if e != nil {
		return nil, e
	}
	return &ReviewedClipboardRequestFile{source: source, info: info, digest: digest}, nil
}

// ApproveClipboardRequestFile opens only the locally selected regular file,
// not any value supplied by the recipient. It sends bytes over authenticated
// loopback; the daemon derives the recipient and name from the current notice.
func ApproveClipboardRequestFile(ctx context.Context, state string, notice ClipboardRequestNotice, source string, reviewed *ReviewedClipboardRequestFile) (string, error) {
	fail := errors.New("could not confirm the approved file was queued")
	if reviewed == nil || reviewed.source != source || reviewed.Size() != notice.FileRef.SizeBytes || filepath.Base(source) != notice.FileRef.Name || !validRequestID(notice.ID) {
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
	f, actual, e := openNoticeFile(source, reviewed.Size())
	if e != nil {
		return "", errors.New("the selected file changed; select it again")
	}
	defer f.Close()
	if !sameNoticeFile(reviewed.info, actual) {
		return "", errors.New("the selected file changed; select it again")
	}
	digest, e := digestNoticeFile(ctx, f, actual)
	if e != nil || digest != reviewed.digest {
		return "", errors.New("the selected file changed; select it again")
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return "", fail
	}
	if !time.Now().Before(notice.Expires) || ctx.Err() != nil {
		return "", errors.New("file request expired")
	}
	body := http.NoBody
	var reader io.ReadCloser = body
	if actual.Size() > 0 {
		reader = io.NopCloser(&noticeFileReader{f: f, state: actual, left: actual.Size(), digest: sha256.New(), expected: reviewed.digest})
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
