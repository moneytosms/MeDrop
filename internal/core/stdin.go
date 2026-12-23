package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const streamFileLimit int64 = 512 << 20
const streamSpoolLimit int64 = 1 << 30
const streamEntries = 64

func spoolPath(id string) string { return filepath.Join(".stdin", id) }
func spoolID(id string) bool {
	b, e := hex.DecodeString(id)
	return e == nil && len(b) == 32
}

func (d *daemon) removeSpool(id string) {
	if spoolID(id) {
		_ = d.root.Remove(spoolPath(id))
	}
}

// The state lock makes this safe at startup: no other process is reading or
// writing this spool. Retain only files referenced by unfinished jobs.
func (d *daemon) sweepStreamSpool() error {
	if e := d.root.Mkdir(".stdin", 0700); e != nil && !os.IsExist(e) {
		return e
	}
	st, e := d.root.Lstat(".stdin")
	if e != nil || !st.IsDir() {
		return errors.New("invalid stream spool directory")
	}
	f, e := d.root.Open(".stdin")
	if e != nil {
		return e
	}
	defer f.Close()
	keep := map[string]bool{}
	for _, j := range d.data.Queue {
		if j.Spooled && j.Status != "complete" {
			keep[j.ID] = true
		}
	}
	for {
		ents, e := f.ReadDir(64)
		for _, ent := range ents {
			if spoolID(ent.Name()) && !keep[ent.Name()] && ent.Type().IsRegular() {
				d.removeSpool(ent.Name())
			}
		}
		if errors.Is(e, io.EOF) {
			return nil
		}
		if e != nil {
			return e
		}
	}
}

func (d *daemon) inputBudget() (int64, error) {
	f, e := d.root.Open(".stdin")
	if e != nil {
		return 0, e
	}
	defer f.Close()
	es, e := f.ReadDir(streamEntries)
	if e != nil && !errors.Is(e, io.EOF) {
		return 0, e
	}
	if len(es) >= streamEntries {
		return 0, errors.New("stream spool count limit")
	}
	left := streamSpoolLimit
	for _, ent := range es {
		i, e := ent.Info()
		if e != nil {
			return 0, e
		}
		if !i.Mode().IsRegular() {
			return 0, errors.New("unexpected stream spool file type")
		}
		if i.Size() >= left {
			return 0, errors.New("stream spool byte limit")
		}
		left -= i.Size()
	}
	return min(left, streamFileLimit), nil
}

type streamApproval struct {
	size          int64
	pin           string
	stillApproved func() bool // called under d.mu, immediately before the durable queue commit
	consume       func()      // called under d.mu only after a successful commit
}

func (d *daemon) receiveStdin(w http.ResponseWriter, r *http.Request) {
	d.receiveStream(w, r, r.URL.Query().Get("peer"), r.URL.Query().Get("name"), nil)
}

type snapshotExpectation struct {
	pin, digest string
	kind        string // internal forwarding preserves the reviewed native content kind
	size        int64
}

func (d *daemon) receiveSnapshot(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	pin, digest := q.Get("fingerprint"), q.Get("sha256")
	if !spoolID(pin) || !spoolID(digest) || strings.ToLower(pin) != pin || strings.ToLower(digest) != digest || r.ContentLength < 0 || r.ContentLength > streamFileLimit {
		http.Error(w, "invalid snapshot metadata", http.StatusBadRequest)
		return
	}
	d.receiveStreamChecked(w, r, q.Get("peer"), q.Get("name"), nil, &snapshotExpectation{pin: pin, digest: digest, size: r.ContentLength})
}

func (d *daemon) receiveStream(w http.ResponseWriter, r *http.Request, peer, name string, approval *streamApproval) {
	d.receiveStreamChecked(w, r, peer, name, approval, nil)
}

func (d *daemon) receiveStreamChecked(w http.ResponseWriter, r *http.Request, peer, name string, approval *streamApproval, snapshot *snapshotExpectation) {
	if !safeName(name) || r.Header.Get("Content-Type") != "application/octet-stream" {
		http.Error(w, "invalid stream metadata", 400)
		return
	}
	if !d.stdinMu.TryLock() {
		http.Error(w, "another stream is being captured", 429)
		return
	}
	defer d.stdinMu.Unlock()
	d.mu.Lock()
	p, ok := d.data.Peers[peer]
	full := len(d.data.Queue) >= 512
	d.mu.Unlock()
	if !ok || full || approval != nil && approval.pin != p.Fingerprint || snapshot != nil && snapshot.pin != p.Fingerprint {
		http.Error(w, "unknown peer or queue full", 409)
		return
	}
	limit, e := d.inputBudget()
	if e != nil || limit <= 0 {
		http.Error(w, "stream spool full or unavailable", 507)
		return
	}
	if approval != nil && r.ContentLength != approval.size {
		http.Error(w, "stream size does not match the file request", 400)
		return
	}
	if r.ContentLength > limit {
		http.Error(w, "stream larger than available spool", 413)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Minute))
	id := random()
	rel := spoolPath(id)
	f, e := d.root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		http.Error(w, "could not stage stream", 507)
		return
	}
	committed := false
	defer func() {
		if !committed {
			d.removeSpool(id)
		}
	}()
	if approval != nil {
		limit = min(limit, approval.size)
	}
	var sink io.Writer = f
	hash := sha256.New()
	if snapshot != nil {
		limit = min(limit, snapshot.size)
		sink = io.MultiWriter(f, hash)
	}
	n, e := io.Copy(sink, http.MaxBytesReader(w, r.Body, limit))
	if e == nil {
		e = f.Sync()
	}
	st, se := f.Stat()
	ce := f.Close()
	var tooBig *http.MaxBytesError
	if errors.As(e, &tooBig) {
		http.Error(w, "stream larger than available spool", 413)
		return
	}
	if e != nil || se != nil || ce != nil || st.Size() != n || approval != nil && approval.size != n || snapshot != nil && (snapshot.size != n || hex.EncodeToString(hash.Sum(nil)) != snapshot.digest) || r.Context().Err() != nil {
		http.Error(w, "incomplete stream or snapshot digest mismatch", 400)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	current, ok := d.data.Peers[peer]
	if !ok || current.Fingerprint != p.Fingerprint || len(d.data.Queue) >= 512 || approval != nil && !approval.stillApproved() {
		http.Error(w, "peer changed or queue full", 409)
		return
	}
	now := time.Now()
	j := Job{ID: id, Peer: peer, TargetFingerprint: p.Fingerprint, Kind: "file", Status: "queued", Next: now, Created: now, Spooled: true,
		Files: []File{{Path: filepath.Join(d.dir, rel), Name: name, Size: n, Digest: strconv.FormatInt(st.ModTime().UnixNano(), 10)}}}
	if snapshot != nil {
		j.Files[0].ExpectedSHA256 = snapshot.digest
		if snapshot.kind != "" {
			j.Kind = snapshot.kind
		}
	}
	d.data.Queue = append(d.data.Queue, j)
	if e = d.save(); e != nil {
		d.data.Queue = d.data.Queue[:len(d.data.Queue)-1]
		http.Error(w, "could not persist stream", 507)
		return
	}
	committed = true
	d.signalQueueLocked()
	w.WriteHeader(http.StatusAccepted)
	if approval != nil {
		approval.consume()
		emit(w, map[string]string{"transfer_id": id})
		return
	}
	emit(w, j)
}
