package core

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type inboxForwardRequest struct {
	key, digest, peer, pin string
}

func parseInboxForward(body io.Reader) (inboxForwardRequest, bool) {
	var q inboxForwardRequest
	dec := json.NewDecoder(body)
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return q, false
	}
	seen := map[string]bool{}
	for dec.More() {
		token, err := dec.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return q, false
		}
		seen[name] = true
		var dst *string
		switch name {
		case "transfer_key":
			dst = &q.key
		case "expected_digest":
			dst = &q.digest
		case "peer":
			dst = &q.peer
		case "target_fingerprint":
			dst = &q.pin
		default:
			return q, false
		}
		if dec.Decode(dst) != nil {
			return q, false
		}
	}
	end, err := dec.Token()
	return q, err == nil && end == json.Delim('}') && dec.Decode(new(any)) == io.EOF &&
		len(seen) == 4 && validInboxTransferKey(q.key) && validReceivingFingerprint(q.digest) &&
		validConfigPeerName(q.peer) == nil && validReceivingFingerprint(q.pin)
}

// Caller holds d.mu. Historical receipts and ambiguous records cannot confer
// permission to forward new content.
func (d *daemon) forwardReceipt(q inboxForwardRequest) (Item, bool) {
	var selected Item
	found := false
	for _, item := range d.data.Inbox {
		if item.TransferKey != q.key {
			continue
		}
		if found || item.Digest != q.digest || item.Dismissed {
			return Item{}, false
		}
		selected, found = item, true
	}
	return selected, found
}

func (d *daemon) controlInboxForward(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	q, ok := parseInboxForward(http.MaxBytesReader(w, r.Body, 2048))
	if !ok || r.URL.ForceQuery || r.URL.RawQuery != "" || r.Context().Err() != nil {
		http.Error(w, "invalid inbox forward", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	item, available := d.forwardReceipt(q)
	p, paired := d.data.Peers[q.peer]
	d.mu.Unlock()
	if !available || !paired || p.Fingerprint != q.pin {
		http.Error(w, "inbox record or destination changed; refresh and review again", http.StatusConflict)
		return
	}
	switch item.Kind {
	case "file", "text", "url", "clipboard":
	default:
		http.Error(w, "unsupported inbox content", http.StatusBadRequest)
		return
	}
	if item.Size < 0 || item.Size > streamFileLimit || item.Kind != "file" && item.Size > 1<<20 || !safeName(item.Name) {
		http.Error(w, "unsupported inbox size or name", http.StatusBadRequest)
		return
	}
	file, err := openManagedInboxForward(d.root, item)
	if err != nil {
		http.Error(w, "verified managed inbox file unavailable; externally stored files need explicit new selection", http.StatusConflict)
		return
	}
	defer file.Close()
	stream := r.Clone(r.Context())
	stream.Body = io.NopCloser(contextReader{ctx: r.Context(), Reader: file})
	stream.ContentLength = item.Size
	stream.Header.Set("Content-Type", "application/octet-stream")
	// Forward only the held managed-inbox descriptor, bounded by the known
	// size. The existing snapshot writer checks the digest while staging and
	// pins it for every subsequent send. Recheck exact visible receipt and
	// destination pin before durable queue commit.
	approval := &streamApproval{size: item.Size, pin: q.pin,
		stillApproved: func() bool {
			current, ok := d.forwardReceipt(q)
			return ok && current == item && r.Context().Err() == nil
		},
		consume: func() {},
	}
	d.receiveStreamChecked(w, stream, q.peer, item.Name, approval,
		&snapshotExpectation{pin: q.pin, digest: q.digest, size: item.Size, kind: item.Kind})
}

// Do not accept a filesystem path from the client. Walk and hold each real
// directory under the daemon's managed inbox, never follow a replaced parent
// outside its root; do not open external absolute receiving paths.
func openManagedInboxForward(state *os.Root, item Item) (*os.File, error) {
	path := filepath.FromSlash(item.Path)
	rel, ok := strings.CutPrefix(path, "inbox"+string(os.PathSeparator))
	if !ok || !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || rel == "." {
		return nil, errors.New("not a managed inbox path")
	}
	parts := strings.Split(rel, string(os.PathSeparator))
	if len(parts) < 1 {
		return nil, errors.New("invalid inbox path")
	}
	root, err := openInboxRealChild(state, "inbox")
	if err != nil {
		return nil, err
	}
	for _, part := range parts[:len(parts)-1] {
		next, e := openInboxRealChild(root, part)
		root.Close()
		if e != nil {
			return nil, e
		}
		root = next
	}
	defer root.Close()
	base := parts[len(parts)-1]
	before, err := root.Lstat(base)
	if err != nil || !before.Mode().IsRegular() || before.Size() != item.Size {
		return nil, errors.New("inbox file changed")
	}
	file, err := root.Open(base)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || !after.Mode().IsRegular() || after.Size() != item.Size {
		file.Close()
		return nil, errors.New("inbox file replaced")
	}
	return file, nil
}

func openInboxRealChild(root *os.Root, name string) (*os.Root, error) {
	before, err := root.Lstat(name)
	if err != nil || !before.IsDir() || before.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("inbox parent unavailable")
	}
	next, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	after, err := next.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		next.Close()
		return nil, errors.New("inbox parent replaced")
	}
	return next, nil
}
