package core

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"deviceshare/internal/syncplan"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type SyncGrant struct {
	Name        string `json:"name"`
	Peer        string `json:"peer"`
	Root        string `json:"root"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Revision    string `json:"revision,omitempty"`
}
type SyncRequest struct {
	expectedFingerprint string
	Peer                string   `json:"peer"`
	Grant               string   `json:"grant"`
	Source              string   `json:"source"`
	DryRun              bool     `json:"dry_run"`
	Exclude             []string `json:"exclude,omitempty"`
}
type SyncFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Bytes  int64  `json:"bytes"`
}
type SyncResult struct {
	Files []SyncFile `json:"files"`
	Bytes int64      `json:"bytes"`
	Error string     `json:"error,omitempty"`
}

var grantName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$`)

const maxSyncSize = 32 << 30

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
		var g SyncGrant
		if !decode(w, r, &g) {
			return
		}
		if !grantName.MatchString(g.Name) {
			http.Error(w, "invalid grant name", 400)
			return
		}
		dir, e := localSyncRoot(g.Root)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		// A sync destination must not write daemon state or an ancestor of it.
		grantPath, err := filepath.Abs(dir)
		if err != nil {
			http.Error(w, "invalid destination", 400)
			return
		}
		state, err := filepath.Abs(d.dir)
		if err != nil {
			http.Error(w, "invalid state directory", 500)
			return
		}
		if canonical, e := filepath.EvalSymlinks(state); e == nil {
			state = canonical
		}
		if under(grantPath, state) || under(state, grantPath) {
			http.Error(w, "destination overlaps daemon state", 400)
			return
		}
		g.Root = dir
		g.Revision = random()
		d.syncMu.Lock()
		defer d.syncMu.Unlock()
		d.mu.Lock()
		defer d.mu.Unlock()
		p, ok := d.data.Peers[g.Peer]
		if !ok {
			http.Error(w, "unknown peer", 400)
			return
		}
		g.Fingerprint = p.Fingerprint
		if d.data.Grants == nil {
			d.data.Grants = map[string]SyncGrant{}
		}
		old, exists := d.data.Grants[g.Name]
		if !exists && len(d.data.Grants) >= 64 {
			http.Error(w, "grant limit", 507)
			return
		}
		d.data.Grants[g.Name] = g
		if e = d.save(); e != nil {
			if exists {
				d.data.Grants[g.Name] = old
			} else {
				delete(d.data.Grants, g.Name)
			}
			http.Error(w, "could not save grant", 500)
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
		d.syncMu.Lock()
		defer d.syncMu.Unlock()
		d.mu.Lock()
		defer d.mu.Unlock()
		old, exists := d.data.Grants[n]
		if !exists {
			http.NotFound(w, r)
			return
		}
		delete(d.data.Grants, n)
		if e := d.save(); e != nil {
			d.data.Grants[n] = old
			http.Error(w, "could not revoke grant", 500)
			return
		}
		emit(w, map[string]bool{"ok": true})
	}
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
	if !ok || q.expectedFingerprint != "" && q.expectedFingerprint != p.Fingerprint {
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
	}}, DialContext: (&net.Dialer{Timeout: 4 * time.Second}).DialContext, TLSHandshakeTimeout: 6 * time.Second}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: 46 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req := func(method, rel string, body io.Reader, size int64, old, revision, current string, deltaSize int64) (*http.Response, error) {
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
		return cl.Do(qh)
	}
	visited := 0
	e = filepath.WalkDir(src, func(abs string, ent os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if e = r.Context().Err(); e != nil {
			return e
		}
		if abs == src {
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
		if excluded {
			if ent.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if ent.IsDir() {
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
		old, e := req("HEAD", wire, nil, 0, "", "", "", -1)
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
		out.Bytes = i.Size()
		out.Status = "update"
		if prev == "-" {
			out.Status = "create"
		}
		if !q.DryRun {
			revision := old.Header.Get("X-Sync-Revision")
			if prev != "-" && i.Size() >= int64(syncplan.DeltaBlockSize) {
				signatures, e := req("POST", wire, nil, 0, prev, revision, digest, -1)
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
					res, e := req("PUT", wire, rd, -1, prev, revision, digest, i.Size())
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
			res, e := req("PUT", wire, body, i.Size(), prev, revision, digest, -1)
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
	return ans, e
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
		e = f.Chmod(mode)
	}
	if e == nil {
		e = f.Sync()
	}
	c := f.Close()
	if e != nil || c != nil {
		http.Error(w, "content verification failed", 422)
		return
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
