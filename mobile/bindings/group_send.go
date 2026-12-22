package bindings

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"deviceshare/internal/client"
)

var errAndroidGroup = errors.New("reviewed multi-device queue not confirmed")

const androidFanoutLimit int64 = 512 << 20

// ListMultiSendPeers returns only already-paired identities, never discovery.
func (s *Session) ListMultiSendPeers() (string, error) {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil {
		return "", errAndroidGroup
	}
	peers, e := client.ListReviewablePeers(s.ctx, s.state)
	if e != nil {
		return "", errAndroidGroup
	}
	raw, e := json.Marshal(peers)
	return string(raw), e
}

// QueueMultiSendFile accepts one explicitly staged app-private regular file and
// exact reviewed identities. Shared enqueue checks every pin atomically for
// each individual queue operation; the batch may partially succeed.
func (s *Session) QueueMultiSendFile(source string, size int64, selected string) (string, error) {
	if s == nil || s.ctx == nil || s.ctx.Err() != nil || size < 0 || size > androidFanoutLimit || len(selected) > 32768 {
		return "", errAndroidGroup
	}
	var peers []client.ReviewedGroupMember
	d := json.NewDecoder(bytes.NewBufferString(selected))
	d.DisallowUnknownFields()
	if d.Decode(&peers) != nil || d.Decode(new(any)) != io.EOF || len(peers) < 2 || len(peers) > 64 {
		return "", errAndroidGroup
	}
	seen := map[string]bool{}
	pins := map[string]bool{}
	for _, p := range peers {
		if !validReviewedBookPeer(p.Name, p.Fingerprint) || seen[p.Name] || pins[p.Fingerprint] {
			return "", errAndroidGroup
		}
		seen[p.Name] = true
		pins[p.Fingerprint] = true
	}
	root, e := filepath.Abs(filepath.Join(s.state, "..", "outbox"))
	if e != nil {
		return "", errAndroidGroup
	}
	path, e := filepath.Abs(source)
	if e != nil {
		return "", errAndroidGroup
	}
	rel, e := filepath.Rel(root, path)
	if e != nil {
		return "", errAndroidGroup
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "fanout-") || len(parts[0]) != 43 {
		return "", errAndroidGroup
	}
	rootInfo, e := os.Lstat(root)
	if e != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return "", errAndroidGroup
	}
	canonicalRoot, e := filepath.EvalSymlinks(root)
	if e != nil {
		return "", errAndroidGroup
	}
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != filepath.Join(canonicalRoot, rel) {
		return "", errAndroidGroup
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() != size {
		return "", errAndroidGroup
	}
	result := client.QueueReviewedPeers(s.ctx, s.state, path, peers)
	raw, e := json.Marshal(result)
	return string(raw), e
}
