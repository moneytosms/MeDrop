package bindings

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deviceshare/internal/client"
)

var errSenderNotice = errors.New("file request action not confirmed")

const androidRequestLimit int64 = 512 << 20

type senderNotice struct {
	client.ClipboardRequestNotice
	Fingerprint string `json:"fingerprint"`
}

func (s *Session) senderNotices() ([]senderNotice, error) {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil {
		return nil, errSenderNotice
	}
	notices, e := client.ClipboardRequestNotices(s.ctx, s.state)
	if e != nil {
		return nil, errSenderNotice
	}
	raw, e := s.Call("GET", "peers", "")
	if e != nil {
		return nil, errSenderNotice
	}
	var peers []struct {
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	if json.Unmarshal([]byte(raw), &peers) != nil {
		return nil, errSenderNotice
	}
	out := []senderNotice{}
	for _, n := range notices {
		for _, p := range peers {
			if p.Name == n.Peer && validReferencePeer(p.Name, p.Fingerprint) && time.Now().Before(n.Expires) {
				out = append(out, senderNotice{ClipboardRequestNotice: n, Fingerprint: p.Fingerprint})
				break
			}
		}
	}
	return out, nil
}

// ClipboardFileRequests returns only live metadata and exact current peer pin.
func (s *Session) ClipboardFileRequests() (string, error) {
	rows, e := s.senderNotices()
	if e != nil {
		return "", e
	}
	raw, e := json.Marshal(rows)
	return string(raw), e
}
func (s *Session) reviewedNotice(id, peer, pin, name string, size int64) (senderNotice, error) {
	rows, e := s.senderNotices()
	if e != nil {
		return senderNotice{}, e
	}
	for _, n := range rows {
		if n.ID == id && n.Peer == peer && n.Fingerprint == pin && n.FileRef.Name == name && n.FileRef.SizeBytes == size {
			return n, nil
		}
	}
	return senderNotice{}, errSenderNotice
}
func (s *Session) DismissFileRequest(id, peer, pin, name string, size int64) error {
	if _, e := s.reviewedNotice(id, peer, pin, name, size); e != nil {
		return e
	}
	if e := client.DismissClipboardRequest(s.ctx, s.state, id); e != nil {
		return errSenderNotice
	}
	return nil
}

// ReviewedRequestFile binds an exact current notice to an app-private selected
// snapshot and the shared client's handle-derived identity and SHA-256.
type ReviewedRequestFile struct {
	engine   *Session
	notice   senderNotice
	source   string
	reviewed *client.ReviewedClipboardRequestFile
	mutex    sync.Mutex
	used     bool
}

func (r *ReviewedRequestFile) Digest() string { return r.reviewed.Digest() }
func (r *ReviewedRequestFile) Size() int64    { return r.reviewed.Size() }

// Discard invalidates the one-shot review; Android owns temporary spool cleanup.
func (r *ReviewedRequestFile) Discard() { r.mutex.Lock(); defer r.mutex.Unlock(); r.used = true }

func (s *Session) reviewedRequestSource(name string, size int64, source string) (string, error) {
	if size < 0 || size > androidRequestLimit {
		return "", errSenderNotice
	}
	root, e := filepath.Abs(filepath.Join(s.state, "..", "outbox"))
	if e != nil {
		return "", errSenderNotice
	}
	path, e := filepath.Abs(source)
	if e != nil {
		return "", errSenderNotice
	}
	rel, e := filepath.Rel(root, path)
	if e != nil {
		return "", errSenderNotice
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "reference-") || len(parts[0]) != 46 || parts[1] != name {
		return "", errSenderNotice
	}
	// The trusted private root may have an OS-owned ancestor alias (for
	// example /var or an Android user-data alias). Reject a symlink at the
	// outbox itself and any redirection below the canonical private root.
	rootInfo, e := os.Lstat(root)
	if e != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", errSenderNotice
	}
	canonicalRoot, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", errSenderNotice
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != filepath.Join(canonicalRoot, rel) {
		return "", errSenderNotice
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() != size {
		return "", errSenderNotice
	}
	return path, nil
}

// PrepareFileRequest hashes only the matching private SAF snapshot already
// explicitly chosen by the user. No queue mutation occurs during review.
func (s *Session) PrepareFileRequest(id, peer, pin, name string, size int64, source string) (*ReviewedRequestFile, error) {
	n, e := s.reviewedNotice(id, peer, pin, name, size)
	if e != nil {
		return nil, e
	}
	path, e := s.reviewedRequestSource(name, size, source)
	if e != nil {
		return nil, e
	}
	reviewed, e := client.PrepareClipboardRequestFile(s.ctx, n.ClipboardRequestNotice, path)
	if e != nil {
		return nil, errSenderNotice
	}
	if _, e = s.reviewedNotice(id, peer, pin, name, size); e != nil {
		return nil, e
	}
	return &ReviewedRequestFile{engine: s, notice: n, source: path, reviewed: reviewed}, nil
}

// ApproveFileRequest consumes only the exact review from this session,
// checks the current pin and notice, and revalidates the selected bytes while
// streaming. Lost receipts never trigger automatic retry.
func (s *Session) ApproveFileRequest(r *ReviewedRequestFile, digest string) (string, error) {
	if r == nil || r.engine != s || r.Digest() != digest {
		return "", errSenderNotice
	}
	r.mutex.Lock()
	if r.used {
		r.mutex.Unlock()
		return "", errSenderNotice
	}
	r.used = true
	r.mutex.Unlock()
	old := r.notice
	n, e := s.reviewedNotice(old.ID, old.Peer, old.Fingerprint, old.FileRef.Name, old.FileRef.SizeBytes)
	if e != nil || !n.Expires.Equal(old.Expires) {
		return "", errSenderNotice
	}
	path, e := s.reviewedRequestSource(old.FileRef.Name, old.FileRef.SizeBytes, r.source)
	if e != nil {
		return "", e
	}
	receipt, e := client.ApproveClipboardRequestFile(s.ctx, s.state, n.ClipboardRequestNotice, path, r.reviewed)
	if e != nil {
		return "", errSenderNotice
	}
	return receipt, nil
}
