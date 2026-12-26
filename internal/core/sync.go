package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"deviceshare/internal/syncplan"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type SyncGrant struct {
	Name          string `json:"name"`
	Peer          string `json:"peer"`
	Root          string `json:"root"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	Revision      string `json:"revision,omitempty"`
	AllowDelete   bool   `json:"allow_delete,omitempty"`
	AllowMetadata bool   `json:"allow_metadata,omitempty"`
}
type SyncRequest struct {
	expectedFingerprint string
	TargetFingerprint   string   `json:"target_fingerprint,omitempty"`
	Peer                string   `json:"peer"`
	Grant               string   `json:"grant"`
	Source              string   `json:"source"`
	DryRun              bool     `json:"dry_run"`
	Exclude             []string `json:"exclude,omitempty"`
	GitIgnore           bool     `json:"gitignore,omitempty"`
	Delete              bool     `json:"delete,omitempty"`
	PreserveTimes       bool     `json:"preserve_times,omitempty"`
	PreserveMode        bool     `json:"preserve_mode,omitempty"`
}
type SyncFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Bytes  int64  `json:"bytes"`
}
type SyncResult struct {
	Files   []SyncFile `json:"files"`
	Bytes   int64      `json:"bytes"`
	Deleted []string   `json:"deleted,omitempty"`
	Error   string     `json:"error,omitempty"`
}

var grantName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$`)

const maxSyncSize = 32 << 30

// Optional metadata headers sent only on file writes when requested by the
// sender and accepted by the receiver's grant. Permission bits are limited to
// 0777; setuid/setgid/sticky bits are never accepted.
const (
	syncModeHeader  = "X-Sync-Mode"
	syncMtimeHeader = "X-Sync-Mtime"
	maxSyncManifest = 4096
	maxSyncBody     = 8 << 20
	maxSyncState    = 8 << 20
)

// Explicit deletion protocol. A sender must set "delete": true and send a
// complete manifest of the paths currently in scope. The receiver compares
// that manifest with the last one it recorded for the same grant revision and
// only deletes previously synced paths that match their recorded digest. A
// destination-only file is never in that baseline and cannot be deleted.
type syncManifestEntry struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}
type syncManifestRequest struct {
	Paths []syncManifestEntry `json:"paths"`
}
type syncManifestResult struct {
	Deleted []string `json:"deleted"`
	Skipped []string `json:"skipped,omitempty"`
}
type syncManifestState struct {
	Peer     string            `json:"peer"`
	Revision string            `json:"revision"`
	Paths    map[string]string `json:"paths"`
}

func syncManifestPath(dir, name string) string {
	return filepath.Join(dir, "sync-manifests", name+".json")
}

func (d *daemon) removeSyncManifest(name string) {
	_ = os.Remove(syncManifestPath(d.dir, name))
}

func (d *daemon) loadSyncManifest(name string) (syncManifestState, error) {
	var st syncManifestState
	f, e := os.Open(syncManifestPath(d.dir, name))
	if os.IsNotExist(e) {
		return st, nil
	}
	if e != nil {
		return st, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil {
		return st, e
	}
	if !info.Mode().IsRegular() || info.Size() > maxSyncState {
		return st, errors.New("invalid manifest state file")
	}
	dec := json.NewDecoder(io.LimitReader(f, maxSyncState+1))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&st); e != nil {
		return st, e
	}
	if len(st.Paths) > maxSyncManifest {
		return st, errors.New("manifest state exceeds file limit")
	}
	for p, digest := range st.Paths {
		if !syncRel(p) || !validSyncDigest(digest) {
			return st, errors.New("invalid manifest state entry")
		}
	}
	return st, nil
}

func (d *daemon) saveSyncManifest(name string, st syncManifestState) error {
	dir := filepath.Join(d.dir, "sync-manifests")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	b, e := json.Marshal(st)
	if e != nil {
		return e
	}
	if len(b) > maxSyncState {
		return errors.New("manifest state too large")
	}
	return atomic(syncManifestPath(d.dir, name), b)
}

func validSyncDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, e := hex.DecodeString(s)
	return e == nil
}

func encodeSyncMode(m os.FileMode) string {
	return strconv.FormatUint(uint64(m.Perm()&0777), 8)
}

type syncMeta struct {
	mode  string
	mtime string
}

func localSyncRoot(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("absolute directory required")
	}
	p = filepath.Clean(p)
	c, e := filepath.EvalSymlinks(p)
	if e != nil || c != p || filepath.Dir(p) == p {
		return "", errors.New("use a real, non-root directory without symlink components")
	}
	i, e := os.Stat(p)
	if e != nil || !i.IsDir() {
		return "", errors.New("directory does not exist")
	}
	return p, nil
}

func (d *daemon) createSyncGrant(g SyncGrant, requireNew bool, expectedRaw string) (SyncGrant, int, string) {
	expected := strings.ToLower(expectedRaw)
	if expected != "" && !validSyncDigest(expected) {
		return SyncGrant{}, http.StatusBadRequest, "invalid expected peer fingerprint"
	}
	if !grantName.MatchString(g.Name) {
		return SyncGrant{}, http.StatusBadRequest, "invalid grant name"
	}
	dir, e := localSyncRoot(g.Root)
	if e != nil {
		return SyncGrant{}, http.StatusBadRequest, e.Error()
	}
	// A sync destination must not write daemon state or an ancestor of it.
	grantPath, err := filepath.Abs(dir)
	if err != nil {
		return SyncGrant{}, http.StatusBadRequest, "invalid destination"
	}
	state, err := filepath.Abs(d.dir)
	if err != nil {
		return SyncGrant{}, http.StatusInternalServerError, "invalid state directory"
	}
	if canonical, e := filepath.EvalSymlinks(state); e == nil {
		state = canonical
	}
	if under(grantPath, state) || under(state, grantPath) {
		return SyncGrant{}, http.StatusBadRequest, "destination overlaps daemon state"
	}
	g.Root = dir
	g.Revision = random()
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	p, ok := d.data.Peers[g.Peer]
	if expected != "" && (!ok || p.Fingerprint != expected) {
		return SyncGrant{}, http.StatusConflict, "paired sender changed; select it again"
	}
	if !ok {
		return SyncGrant{}, http.StatusBadRequest, "unknown peer"
	}
	g.Fingerprint = p.Fingerprint
	if d.data.Grants == nil {
		d.data.Grants = map[string]SyncGrant{}
	}
	old, exists := d.data.Grants[g.Name]
	if requireNew && exists {
		return SyncGrant{}, http.StatusConflict, "grant already exists"
	}
	if !exists && len(d.data.Grants) >= 64 {
		return SyncGrant{}, http.StatusInsufficientStorage, "grant limit"
	}
	d.data.Grants[g.Name] = g
	if e = d.save(); e != nil {
		if exists {
			d.data.Grants[g.Name] = old
		} else {
			delete(d.data.Grants, g.Name)
		}
		return SyncGrant{}, http.StatusInternalServerError, "could not save grant"
	}
	// A new grant revision invalidates any previously recorded baseline.
	d.removeSyncManifest(g.Name)
	return g, 0, ""
}

func (d *daemon) controlSync(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/sync/watches" {
		d.controlWatch(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/sync/grants":
		d.mu.Lock()
		defer d.mu.Unlock()
		a := []SyncGrant{}
		for _, g := range d.data.Grants {
			a = append(a, g)
		}
		emit(w, a)
	case "POST /v1/sync/grants":
		var request struct {
			SyncGrant
			RequireNew              bool   `json:"require_new,omitempty"`
			ExpectedPeerFingerprint string `json:"expected_peer_fingerprint,omitempty"`
		}
		if !decode(w, r, &request) {
			return
		}
		g, status, msg := d.createSyncGrant(request.SyncGrant, request.RequireNew, request.ExpectedPeerFingerprint)
		if status != 0 {
			http.Error(w, msg, status)
			return
		}
		emit(w, g)
	case "POST /v1/sync":
		var q SyncRequest
		if !decode(w, r, &q) {
			return
		}
		ans, e := d.runSync(r, q)
		if e != nil {
			ans.Error = e.Error()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(409)
		}
		emit(w, ans)
	default:
		prefix := "/v1/sync/grants/"
		if r.Method != "DELETE" || !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		n := strings.TrimPrefix(r.URL.Path, prefix)
		var expected string
		if r.URL.RawQuery != "" {
			fields, err := url.ParseQuery(r.URL.RawQuery)
			values := fields["expected_revision"]
			if err != nil || len(fields) != 1 || len(values) != 1 || !validSyncDigest(values[0]) {
				http.Error(w, "invalid grant revision", http.StatusBadRequest)
				return
			}
			expected = strings.ToLower(values[0])
		}
		d.revokeSyncGrant(w, r, n, expected)
	}
}

func (d *daemon) revokeSyncGrant(w http.ResponseWriter, r *http.Request, n, expected string) {
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	old, exists := d.data.Grants[n]
	if expected != "" && (!exists || old.Revision != expected) {
		http.Error(w, "receiving grant changed; refresh before removing it", http.StatusConflict)
		return
	}
	if !exists {
		http.NotFound(w, r)
		return
	}
	delete(d.data.Grants, n)
	if e := d.save(); e != nil {
		d.data.Grants[n] = old
		http.Error(w, "could not revoke grant", http.StatusInternalServerError)
		return
	}
	d.removeSyncManifest(n)
	emit(w, map[string]bool{"ok": true})
}

func under(parent, path string) bool {
	r, e := filepath.Rel(parent, path)
	return e == nil && (r == "." || filepath.IsLocal(r))
}
func syncRel(p string) bool {
	if !safeRelative(p) || strings.Contains(p, "\\") {
		return false
	}
	for _, x := range strings.Split(p, "/") {
		if strings.HasPrefix(x, ".") {
			return false
		}
	}
	return true
}
func checkParents(root *os.Root, rel string) error {
	sep := string(filepath.Separator)
	parts := strings.Split(rel, sep)
	for i := 1; i < len(parts); i++ {
		st, e := root.Lstat(strings.Join(parts[:i], sep))
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if !st.IsDir() {
			return errors.New("non-directory or symlink in destination")
		}
	}
	return nil
}
func syncDigest(root *os.Root, rel string) (digest string, mode os.FileMode, err error) {
	if e := checkParents(root, rel); e != nil {
		return "", 0, e
	}
	i, e := root.Lstat(rel)
	if os.IsNotExist(e) {
		return "-", 0600, nil
	}
	if e != nil {
		return "", 0, e
	}
	if !i.Mode().IsRegular() || i.Size() > maxSyncSize {
		return "", 0, errors.New("not a supported regular file")
	}
	f, e := root.Open(rel)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	now, e := f.Stat()
	if e != nil || !os.SameFile(now, i) {
		return "", 0, errors.New("file changed")
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, i.Size()+1))
	if e != nil || n != i.Size() {
		return "", 0, errors.New("file changed while reading")
	}
	now, e = f.Stat()
	if e != nil || now.Size() != i.Size() || now.ModTime() != i.ModTime() {
		return "", 0, errors.New("file changed while reading")
	}
	return hex.EncodeToString(h.Sum(nil)), i.Mode().Perm() & 0666, nil
}

func (d *daemon) runSync(r *http.Request, q SyncRequest) (SyncResult, error) {
	d.outgoingSyncMu.Lock()
	defer d.outgoingSyncMu.Unlock()
	ans := SyncResult{Files: []SyncFile{}}
	if len(q.Exclude) > 256 {
		return ans, errors.New("too many exclude patterns")
	}
	for _, glob := range q.Exclude {
		if glob == "" || len(glob) > 1024 || strings.ContainsAny(glob, "\\\x00") {
			return ans, errors.New("invalid exclude pattern")
		}
		if _, err := path.Match(glob, "validation"); err != nil {
			return ans, errors.New("invalid exclude pattern")
		}
	}
	if !grantName.MatchString(q.Grant) {
		return ans, errors.New("invalid grant")
	}
	d.mu.Lock()
	p, ok := d.data.Peers[q.Peer]
	d.mu.Unlock()
	if q.TargetFingerprint != "" && (!q.DryRun || !validSyncDigest(q.TargetFingerprint)) {
		return ans, errors.New("an explicit target pin requires a dry run and a valid fingerprint")
	}
	if !ok || q.expectedFingerprint != "" && q.expectedFingerprint != p.Fingerprint || q.TargetFingerprint != "" && q.TargetFingerprint != p.Fingerprint {
		return ans, errors.New("unknown peer or scheduled peer identity changed")
	}
	src, e := localSyncRoot(q.Source)
	if e != nil {
		return ans, e
	}
	state, e := filepath.Abs(d.dir)
	if e != nil {
		return ans, errors.New("invalid state directory")
	}
	if canon, e := filepath.EvalSymlinks(state); e == nil {
		state = canon
	}
	if under(src, state) || under(state, src) {
		return ans, errors.New("source overlaps daemon state")
	}
	root, e := os.OpenRoot(src)
	if e != nil {
		return ans, e
	}
	defer root.Close()
	tr := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if e := validCert(raw); e != nil {
			return e
		}
		if fingerprint(raw[0]) != p.Fingerprint {
			return errors.New("certificate pin mismatch")
		}
		return nil
	}}, DialContext: d.dialPeer(p.Fingerprint, 4*time.Second), TLSHandshakeTimeout: 6 * time.Second}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: 46 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req := func(method, rel string, body io.Reader, size int64, old, revision, current string, deltaSize int64, meta syncMeta) (*http.Response, error) {
		qh, e := http.NewRequestWithContext(r.Context(), method, peerURL(p.Address, "/peer/v1/sync"), body)
		if e != nil {
			return nil, e
		}
		qh.ContentLength = size
		if deltaSize >= 0 {
			qh.Header.Set("X-Sync-Delta", strconv.FormatInt(deltaSize, 10))
		}
		qh.Header.Set("X-Sync-Grant", q.Grant)
		qh.Header.Set("X-Sync-Path", hex.EncodeToString([]byte(rel)))
		qh.Header.Set("X-Sync-Expected", old)
		qh.Header.Set("X-Sync-Revision", revision)
		qh.Header.Set("X-Sync-SHA256", current)
		if meta.mode != "" {
			qh.Header.Set(syncModeHeader, meta.mode)
		}
		if meta.mtime != "" {
			qh.Header.Set(syncMtimeHeader, meta.mtime)
		}
		return cl.Do(qh)
	}
	visited := 0
	var ignore syncplan.GitIgnore
	manifest := []syncManifestEntry{}
	e = filepath.WalkDir(src, func(abs string, ent os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = r.Context().Err(); e != nil {
			return e
		}
		if abs == src {
			if q.GitIgnore {
				return ignore.Load(root, "")
			}
			return nil
		}
		visited++
		if visited > syncplan.MaxEntries {
			return errors.New("sync traversal exceeds entry limit")
		}
		rel, err := filepath.Rel(src, abs)
		if err != nil {
			return err
		}
		wire := filepath.ToSlash(rel)
		excluded := strings.HasPrefix(ent.Name(), ".")
		for _, glob := range q.Exclude {
			matched, _ := path.Match(glob, wire)
			basename, _ := path.Match(glob, ent.Name())
			if matched || basename {
				excluded = true
				break
			}
		}
		if !excluded && q.GitIgnore && ignore.Ignore(wire, ent.IsDir()) {
			excluded = true
		}
		if excluded {
			if ent.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if ent.IsDir() {
			if q.GitIgnore {
				if e = ignore.Load(root, wire); e != nil {
					return e
				}
			}
			return nil
		}
		if len(ans.Files) >= 4096 {
			return errors.New("manifest exceeds 4096 files")
		}
		if !syncRel(wire) {
			return errors.New("unsafe source path")
		}
		digest, _, e := syncDigest(root, rel)
		if e != nil {
			return e
		}
		if digest == "-" {
			return errors.New("missing source")
		}
		if q.Delete {
			manifest = append(manifest, syncManifestEntry{Path: wire, SHA256: digest})
		}
		old, e := req("HEAD", wire, nil, 0, "", "", "", -1, syncMeta{})
		if e != nil {
			return e
		}
		old.Body.Close()
		if old.StatusCode != 200 {
			return fmt.Errorf("preview rejected for %s (HTTP %d)", wire, old.StatusCode)
		}
		prev := old.Header.Get("X-Sync-SHA256")
		out := SyncFile{Path: wire, Status: "unchanged"}
		if prev == digest {
			ans.Files = append(ans.Files, out)
			return nil
		}
		f, e := root.Open(rel)
		if e != nil {
			return e
		}
		defer f.Close()
		i, e := f.Stat()
		if e != nil || !i.Mode().IsRegular() || i.Size() > maxSyncSize {
			return errors.New("source changed")
		}
		var meta syncMeta
		if q.PreserveMode {
			meta.mode = encodeSyncMode(i.Mode())
		}
		if q.PreserveTimes {
			meta.mtime = strconv.FormatInt(i.ModTime().UnixNano(), 10)
		}
		out.Bytes = i.Size()
		out.Status = "update"
		if prev == "-" {
			out.Status = "create"
		}
		if !q.DryRun {
			revision := old.Header.Get("X-Sync-Revision")
			if prev != "-" && i.Size() >= int64(syncplan.DeltaBlockSize) {
				signatures, e := req("POST", wire, nil, 0, prev, revision, digest, -1, syncMeta{})
				if e != nil {
					return e
				}
				var sigs []syncplan.BlockSignature
				if signatures.StatusCode == 200 {
					e = json.NewDecoder(io.LimitReader(signatures.Body, 2<<20)).Decode(&sigs)
				} else {
					e = fmt.Errorf("signatures rejected (HTTP %d)", signatures.StatusCode)
				}
				signatures.Body.Close()
				if e != nil {
					return e
				}
				if len(sigs) > 4096 {
					return errors.New("signature limit exceeded")
				}
				if len(sigs) > 0 {
					rd, wr := io.Pipe()
					type planned struct {
						stats syncplan.DeltaStats
						err   error
					}
					done := make(chan planned, 1)
					go func() {
						encode := json.NewEncoder(wr)
						stats, e := syncplan.PlanDelta(r.Context(), f, sigs, func(op syncplan.DeltaOp) error { return encode.Encode(op) })
						_ = wr.CloseWithError(e)
						done <- planned{stats, e}
					}()
					res, e := req("PUT", wire, rd, -1, prev, revision, digest, i.Size(), meta)
					rd.Close()
					proof := <-done
					if e != nil {
						return e
					}
					res.Body.Close()
					if res.StatusCode != 200 {
						return fmt.Errorf("delta commit rejected for %s (HTTP %d)", wire, res.StatusCode)
					}
					if proof.err != nil {
						return proof.err
					}
					out.Bytes = proof.stats.LiteralBytes
					ans.Files = append(ans.Files, out)
					ans.Bytes += out.Bytes
					return nil
				}
			}
			var body io.Reader = io.LimitReader(f, i.Size())
			if i.Size() == 0 {
				body = http.NoBody
			}
			res, e := req("PUT", wire, body, i.Size(), prev, revision, digest, -1, meta)
			if e != nil {
				return e
			}
			res.Body.Close()
			if res.StatusCode != 200 {
				return fmt.Errorf("commit rejected for %s (HTTP %d)", wire, res.StatusCode)
			}
		}
		ans.Files = append(ans.Files, out)
		ans.Bytes += out.Bytes
		return nil
	})
	if e != nil {
		return ans, e
	}
	if q.Delete {
		res, err := d.sendSyncManifest(r.Context(), cl, p, q, manifest)
		if err != nil {
			return ans, err
		}
		ans.Deleted = res.Deleted
	}
	return ans, nil
}

// sendSyncManifest asks the receiver to update its recorded baseline and, when
// deletion is authorized there, remove files that were in scope before and are
// absent from the new manifest. Only previously synced paths with matching
// recorded digests can be selected by the receiver.
func (d *daemon) sendSyncManifest(ctx context.Context, cl *http.Client, p Peer, q SyncRequest, entries []syncManifestEntry) (syncManifestResult, error) {
	var out syncManifestResult
	if entries == nil {
		entries = []syncManifestEntry{}
	}
	body, e := json.Marshal(syncManifestRequest{Paths: entries})
	if e != nil {
		return out, e
	}
	qh, e := http.NewRequestWithContext(ctx, "POST", peerURL(p.Address, "/peer/v1/sync"), bytes.NewReader(body))
	if e != nil {
		return out, e
	}
	qh.ContentLength = int64(len(body))
	qh.Header.Set("X-Sync-Grant", q.Grant)
	qh.Header.Set("X-Sync-Action", "manifest")
	qh.Header.Set("X-Sync-Delete", "1")
	if q.DryRun {
		qh.Header.Set("X-Sync-Dry-Run", "1")
	}
	res, e := cl.Do(qh)
	if e != nil {
		return out, e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return out, fmt.Errorf("deletion request rejected (HTTP %d): %s", res.StatusCode, strings.TrimSpace(string(msg)))
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&out); e != nil {
		return syncManifestResult{}, e
	}
	for _, path := range append(append([]string(nil), out.Deleted...), out.Skipped...) {
		if !syncRel(path) {
			return syncManifestResult{}, errors.New("invalid deletion response path")
		}
	}
	if out.Deleted == nil {
		out.Deleted = []string{}
	}
	return out, nil
}
func (d *daemon) receiveSync(w http.ResponseWriter, r *http.Request) {
	if (r.Method != "HEAD" && r.Method != "PUT" && r.Method != "POST") || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "forbidden", 403)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		http.Error(w, "busy", 429)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(45 * time.Minute))
	if action := r.Header.Get("X-Sync-Action"); action != "" {
		if action != "manifest" {
			http.Error(w, "invalid sync action", 400)
			return
		}
		d.receiveSyncManifest(w, r)
		return
	}
	fp := fingerprint(r.TLS.PeerCertificates[0].Raw)
	name := r.Header.Get("X-Sync-Grant")
	b, e := hex.DecodeString(r.Header.Get("X-Sync-Path"))
	if e != nil || !grantName.MatchString(name) || !syncRel(string(b)) {
		http.Error(w, "invalid sync path", 400)
		return
	}
	rel := filepath.FromSlash(string(b))
	d.mu.Lock()
	g, ok := d.data.Grants[name]
	p, paired := d.data.Peers[g.Peer]
	d.mu.Unlock()
	if !ok || !paired || g.Fingerprint != fp || p.Fingerprint != fp {
		http.Error(w, "grant denied", 403)
		return
	}
	if _, e = localSyncRoot(g.Root); e != nil {
		http.Error(w, "destination unavailable", 409)
		return
	}
	root, e := os.OpenRoot(g.Root)
	if e != nil {
		http.Error(w, "destination unavailable", 409)
		return
	}
	defer root.Close()
	current, mode, e := syncDigest(root, rel)
	if e != nil {
		http.Error(w, "destination unavailable", 409)
		return
	}
	if r.Method == "HEAD" {
		w.Header().Set("X-Sync-SHA256", current)
		w.Header().Set("X-Sync-Revision", g.Revision)
		w.WriteHeader(200)
		return
	}
	if current != r.Header.Get("X-Sync-Expected") || g.Revision != r.Header.Get("X-Sync-Revision") {
		http.Error(w, "destination changed", 409)
		return
	}
	if r.Method == "POST" {
		if current == "-" {
			http.Error(w, "baseline absent", 409)
			return
		}
		old, e := root.Open(rel)
		if e != nil {
			http.Error(w, "baseline unavailable", 409)
			return
		}
		defer old.Close()
		info, e := old.Stat()
		if e != nil || !info.Mode().IsRegular() {
			http.Error(w, "invalid baseline", 409)
			return
		}
		sig, e := syncplan.SignBlocks(r.Context(), old, info.Size())
		if e != nil {
			http.Error(w, "could not sign baseline", 409)
			return
		}
		emit(w, sig)
		return
	}
	wanted := r.Header.Get("X-Sync-SHA256")
	hsh, e := hex.DecodeString(wanted)
	if e != nil || len(hsh) != 32 {
		http.Error(w, "invalid digest", 400)
		return
	}
	total := r.ContentLength
	isDelta := r.Header.Get("X-Sync-Delta") != ""
	if isDelta {
		total, e = strconv.ParseInt(r.Header.Get("X-Sync-Delta"), 10, 64)
		if e != nil || current == "-" {
			http.Error(w, "invalid delta", 400)
			return
		}
	}
	if total < 0 || total > maxSyncSize {
		http.Error(w, "invalid transfer size", 400)
		return
	}
	var preservedMode os.FileMode
	var preservedMtime time.Time
	var hasMode, hasMtime bool
	if g.AllowMetadata {
		if raw := r.Header.Get(syncModeHeader); raw != "" {
			v, err := strconv.ParseUint(raw, 8, 32)
			if err != nil || v > 0777 {
				http.Error(w, "invalid mode", 400)
				return
			}
			preservedMode = os.FileMode(v)
			hasMode = true
		}
		if raw := r.Header.Get(syncMtimeHeader); raw != "" {
			ns, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || ns < 0 {
				http.Error(w, "invalid mtime", 400)
				return
			}
			preservedMtime = time.Unix(0, ns)
			hasMtime = true
		}
	}
	tmp := ".device-share-" + random()
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		http.Error(w, "staging unavailable", 507)
		return
	}
	defer root.Remove(tmp)
	if isDelta {
		func() {
			old, er := root.Open(rel)
			if er != nil {
				e = er
				return
			}
			defer old.Close()
			fi, er := old.Stat()
			if er != nil || !fi.Mode().IsRegular() {
				e = errors.New("invalid baseline")
				return
			}
			cap := 2*total + (8 << 20)
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, cap))
			dec.DisallowUnknownFields()
			var sha [32]byte
			copy(sha[:], hsh)
			_, e = syncplan.RebuildDelta(r.Context(), f, old, fi.Size(), total, sha, func() (syncplan.DeltaOp, error) { var op syncplan.DeltaOp; err := dec.Decode(&op); return op, err })
		}()
	} else {
		h := sha256.New()
		n, er := io.Copy(io.MultiWriter(f, h), io.LimitReader(r.Body, total))
		if er != nil || n != total || hex.EncodeToString(h.Sum(nil)) != wanted {
			e = errors.New("content verification failed")
		}
	}
	if e == nil {
		applyMode := mode
		if hasMode {
			applyMode = preservedMode
		}
		e = f.Chmod(applyMode)
	}
	if e == nil {
		e = f.Sync()
	}
	c := f.Close()
	if e != nil || c != nil {
		http.Error(w, "content verification failed", 422)
		return
	}
	if hasMtime {
		if e = root.Chtimes(tmp, preservedMtime, preservedMtime); e != nil {
			http.Error(w, "metadata apply failed", 422)
			return
		}
	}
	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	latest, ok := d.data.Grants[name]
	p, paired = d.data.Peers[g.Peer]
	if !ok || !paired || latest != g || p.Fingerprint != fp || r.Context().Err() != nil {
		http.Error(w, "grant changed", 403)
		return
	}
	current, _, e = syncDigest(root, rel)
	if e != nil || current != r.Header.Get("X-Sync-Expected") {
		http.Error(w, "destination changed", 409)
		return
	}
	if e = root.MkdirAll(filepath.Dir(rel), 0700); e != nil {
		http.Error(w, "destination unavailable", 409)
		return
	}
	if current == "-" {
		e = root.Link(tmp, rel)
	} else {
		e = root.Rename(tmp, rel)
	}
	if e != nil {
		http.Error(w, "atomic publish failed", 409)
		return
	}
	w.WriteHeader(200)
}

// receiveSyncManifest updates the per-grant baseline manifest used for explicit
// deletion. It is reachable only from an authenticated, paired peer with a
// live grant whose AllowDelete flag is true. Deletions are limited to paths
// recorded by an earlier manifest with a matching current digest; symlinks,
// traversal names, missing files and locally modified files are never removed.
func (d *daemon) receiveSyncManifest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.Error(w, "forbidden", 403)
		return
	}
	if r.Header.Get("X-Sync-Delete") != "1" {
		http.Error(w, "explicit delete request required", 400)
		return
	}
	fp := fingerprint(r.TLS.PeerCertificates[0].Raw)
	name := r.Header.Get("X-Sync-Grant")
	if !grantName.MatchString(name) {
		http.Error(w, "invalid grant", 400)
		return
	}
	d.mu.Lock()
	g, ok := d.data.Grants[name]
	p, paired := d.data.Peers[g.Peer]
	d.mu.Unlock()
	if !ok || !paired || g.Fingerprint != fp || p.Fingerprint != fp {
		http.Error(w, "grant denied", 403)
		return
	}
	if !g.AllowDelete {
		http.Error(w, "deletion not authorized", 403)
		return
	}
	dry := r.Header.Get("X-Sync-Dry-Run") == "1"
	body := http.MaxBytesReader(w, r.Body, maxSyncBody)
	dec := json.NewDecoder(io.LimitReader(body, maxSyncBody+1))
	dec.DisallowUnknownFields()
	var q syncManifestRequest
	if e := dec.Decode(&q); e != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid manifest", 400)
		return
	}
	if len(q.Paths) > maxSyncManifest {
		http.Error(w, "manifest too large", 400)
		return
	}
	newPaths := make(map[string]string, len(q.Paths))
	for _, ent := range q.Paths {
		if !syncRel(ent.Path) || !validSyncDigest(ent.SHA256) {
			http.Error(w, "invalid manifest entry", 400)
			return
		}
		if _, dup := newPaths[ent.Path]; dup {
			http.Error(w, "duplicate manifest entry", 400)
			return
		}
		newPaths[ent.Path] = ent.SHA256
	}
	if _, e := localSyncRoot(g.Root); e != nil {
		http.Error(w, "destination unavailable", 409)
		return
	}
	root, e := os.OpenRoot(g.Root)
	if e != nil {
		http.Error(w, "destination unavailable", 409)
		return
	}
	defer root.Close()

	d.syncMu.Lock()
	defer d.syncMu.Unlock()
	d.mu.Lock()
	latest, ok := d.data.Grants[name]
	p, paired = d.data.Peers[g.Peer]
	if !ok || !paired || latest != g || p.Fingerprint != fp || r.Context().Err() != nil {
		d.mu.Unlock()
		http.Error(w, "grant changed", 403)
		return
	}
	d.mu.Unlock()

	old, e := d.loadSyncManifest(name)
	if e != nil {
		http.Error(w, "manifest state unavailable", 409)
		return
	}
	oldPaths := old.Paths
	if old.Peer != fp || old.Revision != g.Revision {
		oldPaths = nil
	}
	candidates := []string{}
	skipped := []string{}
	for path, want := range oldPaths {
		if _, keep := newPaths[path]; keep {
			continue
		}
		if !syncRel(path) {
			skipped = append(skipped, path)
			continue
		}
		local := filepath.FromSlash(path)
		if e := checkParents(root, local); e != nil {
			skipped = append(skipped, path)
			continue
		}
		info, err := root.Lstat(local)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			skipped = append(skipped, path)
			continue
		}
		current, _, err := syncDigest(root, local)
		if err != nil || current != want {
			skipped = append(skipped, path)
			continue
		}
		candidates = append(candidates, path)
	}
	// Delete deepest paths first so emptied directories can be pruned safely.
	sort.Slice(candidates, func(i, j int) bool {
		di, dj := strings.Count(candidates[i], "/"), strings.Count(candidates[j], "/")
		if di != dj {
			return di > dj
		}
		return candidates[i] < candidates[j]
	})
	sort.Strings(skipped)
	if dry {
		emit(w, syncManifestResult{Deleted: candidates, Skipped: skipped})
		return
	}
	for _, path := range candidates {
		if e := root.Remove(filepath.FromSlash(path)); e != nil && !os.IsNotExist(e) {
			http.Error(w, "deletion failed", 409)
			return
		}
	}
	parents := map[string]struct{}{}
	for _, rel := range candidates {
		for dir := path.Dir(rel); dir != "." && dir != "/" && dir != ""; dir = path.Dir(dir) {
			parents[dir] = struct{}{}
		}
	}
	dirs := make([]string, 0, len(parents))
	for dir := range parents {
		dirs = append(dirs, dir)
	}
	sort.Slice(dirs, func(i, j int) bool {
		di, dj := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/")
		if di != dj {
			return di > dj
		}
		return dirs[i] < dirs[j]
	})
	for _, dir := range dirs {
		local := filepath.FromSlash(dir)
		info, err := root.Lstat(local)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		// Remove only empty directories; non-empty ones remain untouched.
		_ = root.Remove(local)
	}
	if e := d.saveSyncManifest(name, syncManifestState{Peer: fp, Revision: g.Revision, Paths: newPaths}); e != nil {
		http.Error(w, "could not save manifest state", 500)
		return
	}
	emit(w, syncManifestResult{Deleted: candidates, Skipped: skipped})
}
