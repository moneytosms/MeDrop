package core

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Permissions struct {
	Files     bool `json:"files"`
	Text      bool `json:"text"`
	Clipboard bool `json:"clipboard"`
}

func (p Peer) allows(kind string) bool {
	if p.Permissions == nil {
		return true
	}
	switch kind {
	case "file":
		return p.Permissions.Files
	case "text", "url":
		return p.Permissions.Text
	case "clipboard":
		return p.Permissions.Clipboard
	}
	return false
}

type Peer struct {
	Name        string       `json:"name"`
	Address     string       `json:"address"`
	Fingerprint string       `json:"fingerprint"`
	Endpoints   []string     `json:"endpoints,omitempty"`
	Permissions *Permissions `json:"permissions,omitempty"`
}
type Job struct {
	Spooled           bool       `json:"spooled,omitempty"`
	TargetFingerprint string     `json:"target_fingerprint"`
	ID                string     `json:"id"`
	Peer              string     `json:"peer"`
	Paths             []string   `json:"paths"`
	Text              string     `json:"text"`
	Kind              string     `json:"kind"`
	Status            string     `json:"status"`
	Error             string     `json:"error,omitempty"`
	Attempts          int        `json:"attempts"`
	Next              time.Time  `json:"next"`
	Created           time.Time  `json:"created,omitzero"`
	Expires           *time.Time `json:"expires,omitempty"`
	Files             []File     `json:"files,omitempty"`
}
type File struct {
	Relative string `json:"relative,omitempty"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Digest   string `json:"digest"`
}
type Item struct {
	TransferKey string    `json:"transfer_key"`
	Digest      string    `json:"digest"`
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Kind        string    `json:"kind"`
	Size        int64     `json:"size"`
	Sender      string    `json:"sender"`
	Received    time.Time `json:"received"`
}
type db struct {
	Watches  map[string]SyncWatch
	Grants   map[string]SyncGrant
	Peers    map[string]Peer
	PeerBook peerBook
	Queue    []Job
	Inbox    []Item
}
type daemon struct {
	clipboardOffer *clipboardOffer
	stdinMu        sync.Mutex
	outgoingSyncMu sync.Mutex
	watchID        string
	watchCancel    context.CancelFunc
	syncMu         sync.Mutex
	mu             sync.Mutex
	dir            string
	data           db
	cert           tls.Certificate
	inbound        chan struct{}
	root           *os.Root
	active         map[string]struct{}
	jobCancels     map[string]context.CancelFunc
	outbound       *transferProgress // One worker; belongs to the current job.
}

func fingerprint(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
func random() string {
	var b [32]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func atomic(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".pending-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	c := f.Close()
	if e == nil {
		e = c
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func identity(dir string) (tls.Certificate, error) {
	p := filepath.Join(dir, "identity.pem")
	if b, e := os.ReadFile(p); e == nil {
		return tls.X509KeyPair(b, b)
	} else if !os.IsNotExist(e) {
		return tls.Certificate{}, e
	}
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return tls.Certificate{}, e
	}
	sn, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if e != nil {
		return tls.Certificate{}, e
	}
	now := time.Now()
	t := &x509.Certificate{SerialNumber: sn, Subject: pkix.Name{CommonName: "Device Share Peer"}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}}
	der, e := x509.CreateCertificate(rand.Reader, t, t, pub, priv)
	if e != nil {
		return tls.Certificate{}, e
	}
	pk, e := x509.MarshalPKCS8PrivateKey(priv)
	if e != nil {
		return tls.Certificate{}, e
	}
	b := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})...)
	if e = atomic(p, b); e != nil {
		return tls.Certificate{}, e
	}
	return tls.X509KeyPair(b, b)
}
func (d *daemon) save() error {
	b, e := json.Marshal(d.data)
	if e != nil {
		return e
	}
	return atomic(filepath.Join(d.dir, "metadata.json"), b)
}
func (d *daemon) peerByFingerprint(fp string) (Peer, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range d.data.Peers {
		if p.Fingerprint == fp {
			return p, true
		}
	}
	return Peer{}, false
}
func validCert(raw [][]byte) error {
	if len(raw) != 1 {
		return errors.New("exactly one certificate required")
	}
	c, e := x509.ParseCertificate(raw[0])
	if e != nil {
		return e
	}
	now := time.Now()
	if now.Before(c.NotBefore) || now.After(c.NotAfter) {
		return errors.New("certificate expired or not yet valid")
	}
	return nil
}
func Run(ctx context.Context, dir, listen, name string) error {
	if dir == "" || name == "" {
		return errors.New("state and name required")
	}
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if info, e := os.Lstat(dir); e != nil || !info.IsDir() {
		return errors.New("state must be a real directory")
	} else if e = os.Chmod(dir, 0700); e != nil {
		return e
	}
	unlock, e := lockState(filepath.Join(dir, "running.lock"))
	if e != nil {
		return fmt.Errorf("state locked: %w", e)
	}
	defer unlock()
	d := &daemon{dir: dir, data: db{Peers: map[string]Peer{}}, inbound: make(chan struct{}, 4), active: make(map[string]struct{}), jobCancels: make(map[string]context.CancelFunc)}
	if b, e := os.ReadFile(filepath.Join(dir, "metadata.json")); e == nil {
		if e = json.Unmarshal(b, &d.data); e != nil {
			return e
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if d.data.Peers == nil {
		d.data.Peers = map[string]Peer{}
	}
	for i := range d.data.Queue {
		if d.data.Queue[i].Status == "sending" {
			d.data.Queue[i].Status = "queued"
		}
	}
	d.cert, e = identity(dir)
	if e != nil {
		return e
	}
	for _, p := range []string{"inbox", ".partial"} {
		if e = os.MkdirAll(filepath.Join(dir, p), 0700); e != nil {
			return e
		}
	}
	d.root, e = os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer d.root.Close()
	if e = d.sweepStreamSpool(); e != nil {
		return e
	}
	if listen == "" {
		listen = "127.0.0.1:0"
	}
	host, _, splitErr := net.SplitHostPort(listen)
	ip := net.ParseIP(strings.SplitN(host, "%", 2)[0])
	if splitErr != nil || host == "" || (ip != nil && ip.IsUnspecified()) {
		return errors.New("peer listener requires an explicit bind address; wildcard prohibited")
	}
	pl, e := net.Listen("tcp", listen)
	if e != nil {
		return e
	}
	defer pl.Close()
	cl, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return e
	}
	defer cl.Close()
	token := random()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ts := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, ClientAuth: tls.RequireAnyClientCert, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if e := validCert(raw); e != nil {
			return e
		}
		if _, ok := d.peerByFingerprint(fingerprint(raw[0])); !ok {
			return errors.New("untrusted peer certificate")
		}
		return nil
	}}
	peer := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/peer/v1/clipboard/pull" {
			d.receiveClipboard(w, r)
			return
		}
		if r.URL.Path == "/peer/v1/sync" {
			d.receiveSync(w, r)
			return
		}
		d.receive(w, r)
	}), ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192, TLSConfig: ts}
	control := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, MaxHeaderBytes: 8192, IdleTimeout: 15 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != cl.Addr().String() || r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "forbidden", 403)
			return
		}
		if r.Method == "POST" && r.URL.Path == "/v1/stop" {
			emit(w, map[string]bool{"ok": true})
			cancel()
			return
		}
		d.control(w, r, Peer{Name: name, Address: pl.Addr().String(), Fingerprint: fingerprint(d.cert.Certificate[0])})
	})}
	for k, v := range map[string]string{"control.token": token, "control.addr": cl.Addr().String()} {
		p := filepath.Join(dir, k)
		if e = atomic(p, []byte(v)); e != nil {
			return e
		}
		defer os.Remove(p)
	}
	done := make(chan error, 2)
	go func() { done <- peer.ServeTLS(pl, "", "") }()
	go func() { done <- control.Serve(cl) }()
	jobs := make(chan struct{})
	watchDone := make(chan struct{})
	go func() { defer close(watchDone); d.watchLoop(ctx) }()
	go func() { defer close(jobs); d.work(ctx) }()
	select {
	case <-ctx.Done():
	case e = <-done:
		cancel()
	}
	shutdown, s := context.WithTimeout(context.Background(), 3*time.Second)
	defer s()
	_ = control.Shutdown(shutdown)
	_ = peer.Shutdown(shutdown)
	_ = peer.Close()
	<-jobs
	<-watchDone
	d.mu.Lock()
	d.clearClipboardOffer()
	d.mu.Unlock()
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}
func emit(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	a := json.NewDecoder(r.Body)
	a.DisallowUnknownFields()
	if e := a.Decode(v); e != nil || a.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid payload", 400)
		return false
	}
	return true
}
func safeName(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 240 || strings.ContainsAny(s, "/\\:\x00") || strings.TrimRight(s, " .") != s {
		return false
	}
	for _, c := range s {
		if unicode.IsControl(c) || unicode.Is(unicode.Cf, c) || strings.ContainsRune("<>\"|?*", c) {
			return false
		}
	}
	b := strings.ToUpper(strings.TrimRight(strings.SplitN(s, ".", 2)[0], " ."))
	for _, reserved := range []string{"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³"} {
		if b == reserved {
			return false
		}
	}
	if b == "CON" || b == "PRN" || b == "AUX" || b == "NUL" || len(b) == 4 && (strings.HasPrefix(b, "COM") || strings.HasPrefix(b, "LPT")) && b[3] >= '0' && b[3] <= '9' {
		return false
	}
	return true
}
func peerURL(address, path string) string {
	return (&url.URL{Scheme: "https", Host: address, Path: path}).String()
}

func validEndpoint(ep string) bool {
	if len(ep) > 320 || strings.ContainsAny(ep, " /\\@?#\r\n\t") {
		return false
	}
	host, port, e := net.SplitHostPort(ep)
	pp, pe := strconv.Atoi(port)
	return e == nil && pe == nil && host != "" && pp > 0 && pp <= 65535
}
func safeRelative(s string) bool {
	if len(s) > 1024 {
		return false
	}
	parts := strings.Split(s, "/")
	if len(parts) > 24 {
		return false
	}
	for _, p := range parts {
		if !safeName(p) {
			return false
		}
	}
	return true
}
func (d *daemon) control(w http.ResponseWriter, r *http.Request, self Peer) {
	if r.URL.Path == "/v1/clipboard/offer" || r.URL.Path == "/v1/clipboard/pull" || r.URL.Path == "/v1/clipboard/cancel" {
		d.controlClipboard(w, r)
		return
	}
	if r.URL.Path == "/v1/sync/watches" || r.URL.Path == "/v1/sync" || r.URL.Path == "/v1/sync/grants" || strings.HasPrefix(r.URL.Path, "/v1/sync/grants/") {
		d.controlSync(w, r)
		return
	}
	if r.URL.Path == "/v1/peer-book" {
		d.controlPeerBook(w, r)
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "POST /v1/pair-card/preview":
		previewPairCard(w, r)
	case "GET /v1/status":
		emit(w, self)
	case "GET /v1/peers":
		d.mu.Lock()
		defer d.mu.Unlock()
		a := []Peer{}
		for _, p := range d.data.Peers {
			a = append(a, p)
		}
		emit(w, a)
	case "GET /v1/inbox":
		d.mu.Lock()
		defer d.mu.Unlock()
		emit(w, append([]Item{}, d.data.Inbox...))
	case "GET /v1/queue":
		d.mu.Lock()
		rows := make([]queueEntry, 0, len(d.data.Queue))
		now := time.Now()
		for _, job := range d.data.Queue {
			row := queueEntry{Job: job}
			if p := d.outbound; job.Status == "sending" && p != nil && p.id == job.ID {
				snapshot := p.snapshot(now)
				row.Progress = &snapshot
			}
			rows = append(rows, row)
		}
		d.mu.Unlock()
		emit(w, rows)
	case "POST /v1/peers", "POST /v1/revoke":
		var request struct {
			Peer
			RequireExisting bool `json:"require_existing,omitempty"`
			RequireNew      bool `json:"require_new,omitempty"`
		}
		if !decode(w, r, &request) {
			return
		}
		p := request.Peer
		p.Fingerprint = strings.ToLower(p.Fingerprint)
		if request.RequireExisting && request.RequireNew || request.RequireNew && r.URL.Path == "/v1/revoke" {
			http.Error(w, "invalid peer preconditions", 400)
			return
		}
		if p.Name == "" || len(p.Name) > 100 {
			http.Error(w, "invalid peer name", 400)
			return
		}

		d.mu.Lock()
		defer d.mu.Unlock()
		old, exists := d.data.Peers[p.Name]
		comparePin := request.RequireExisting || (r.URL.Path == "/v1/revoke" && p.Fingerprint != "")
		if request.RequireNew && exists || comparePin && (!exists || old.Fingerprint != p.Fingerprint) {
			http.Error(w, "peer changed; reload before editing", 409)
			return
		}
		if r.URL.Path == "/v1/peers" && request.RequireExisting && p.Address == "" && len(p.Endpoints) == 0 {
			p.Address, p.Endpoints = old.Address, old.Endpoints
		}
		if r.URL.Path == "/v1/peers" {
			b, e := hex.DecodeString(p.Fingerprint)
			if e != nil || len(b) != 32 || p.Fingerprint == self.Fingerprint || !validEndpoint(p.Address) || len(p.Endpoints) > 7 {
				http.Error(w, "invalid peer parameters", 400)
				return
			}
			for _, ep := range p.Endpoints {
				if !validEndpoint(ep) {
					http.Error(w, "invalid fallback endpoint", 400)
					return
				}
			}

		}
		revokedGrants := map[string]SyncGrant{}
		oldBook := d.data.PeerBook
		if r.URL.Path == "/v1/revoke" {
			delete(d.data.Peers, p.Name)
			d.data.PeerBook = oldBook.withoutPeer(p.Name)
			for n, g := range d.data.Grants {
				if g.Peer == p.Name {
					revokedGrants[n] = g
					delete(d.data.Grants, n)
				}
			}
		} else {
			for n, v := range d.data.Peers {
				if n != p.Name && v.Fingerprint == p.Fingerprint {
					http.Error(w, "identity already paired", 409)
					return
				}
			}
			if exists && old.Fingerprint != p.Fingerprint {
				http.Error(w, "revoke old identity before pairing", 409)
				return
			}
			if exists && p.Permissions == nil {
				p.Permissions = old.Permissions
			}
			d.data.Peers[p.Name] = p
		}
		if e := d.save(); e != nil {
			if exists {
				d.data.Peers[p.Name] = old
			} else {
				delete(d.data.Peers, p.Name)
			}
			d.data.PeerBook = oldBook
			for n, g := range revokedGrants {
				d.data.Grants[n] = g
			}
			http.Error(w, "could not save peer", 500)
			return
		}
		if r.URL.Path == "/v1/revoke" && exists {
			if d.clipboardOffer != nil && d.clipboardOffer.pin == old.Fingerprint {
				d.clearClipboardOffer()
			}
			for _, j := range d.data.Queue {
				if j.TargetFingerprint == old.Fingerprint {
					if cancel := d.jobCancels[j.ID]; cancel != nil {
						cancel()
					}
				}
			}
		}
		emit(w, map[string]bool{"ok": true})
	case "POST /v1/queue":
		var req struct {
			ID     string `json:"id"`
			Action string `json:"action"`
			After  string `json:"after,omitempty"`
		}
		if !decode(w, r, &req) {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		now := time.Now()
		d.expireJobsLocked(now)
		index := -1
		for i, j := range d.data.Queue {
			if j.ID == req.ID {
				index = i
				break
			}
		}
		if index < 0 {
			http.NotFound(w, r)
			return
		}
		old := append([]Job(nil), d.data.Queue...)
		j := &d.data.Queue[index]
		cancel := false
		switch req.Action {
		case "expire":
			if (j.Status != "queued" && j.Status != "paused") || j.elapsed(now) || d.jobCancels[j.ID] != nil {
				http.Error(w, "set expiry on waiting transfers only", 409)
				return
			}
			deadline, err := transferDeadline(now, req.After)
			if err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			j.Expires = deadline
		case "discard":
			if !j.terminal() || d.jobCancels[j.ID] != nil {
				http.Error(w, "only inactive, terminal jobs can be discarded", 409)
				return
			}
			target := *j
			d.data.Queue = append(d.data.Queue[:index], d.data.Queue[index+1:]...)
			if e := d.save(); e != nil {
				d.data.Queue = old
				http.Error(w, "could not persist discard", 500)
				return
			}
			if target.Spooled {
				d.removeSpool(target.ID)
			}
			if target.Kind != "file" && len(target.Files) > 0 {
				_ = os.Remove(target.Files[0].Path)
			}
			emit(w, map[string]bool{"discarded": true})
			return
		case "pause":
			if j.Status != "queued" && j.Status != "sending" {
				http.Error(w, "cannot pause this state", 409)
				return
			}
			j.Status = "paused"
			j.Error = ""
			cancel = true
		case "resume":
			if j.Status != "paused" || j.elapsed(now) || d.jobCancels[j.ID] != nil {
				http.Error(w, "transfer is not paused or is still stopping", 409)
				return
			}
			j.Status = "queued"
			j.Next = time.Now()
		case "cancel":
			if j.Status != "queued" && j.Status != "sending" && j.Status != "paused" {
				http.Error(w, "cannot cancel this state", 409)
				return
			}
			j.Status = "cancelled"
			j.Error = ""
			cancel = true
		case "retry":
			if (j.Status != "failed" && j.Status != "cancelled") || j.elapsed(now) || d.jobCancels[j.ID] != nil {
				http.Error(w, "cannot retry this state", 409)
				return
			}
			j.Status = "queued"
			j.Error = ""
			j.Next = time.Now()
			j.Attempts = 0
		case "prioritize":
			if j.Status != "queued" {
				http.Error(w, "can prioritize queued transfers only", 409)
				return
			}
			chosen := *j
			copy(d.data.Queue[1:index+1], d.data.Queue[:index])
			d.data.Queue[0] = chosen
			j = &d.data.Queue[0]
		default:
			http.Error(w, "unknown queue action", 400)
			return
		}
		if e := d.save(); e != nil {
			d.data.Queue = old
			http.Error(w, "could not save queue", 500)
			return
		}
		if cancel {
			if f := d.jobCancels[req.ID]; f != nil {
				f()
			}
		}
		emit(w, j)
	case "POST /v1/send-stream":
		d.receiveStdin(w, r)
	case "POST /v1/send":
		var req struct {
			Job
			IncludeHidden bool `json:"include_hidden"`
		}
		if !decode(w, r, &req) {
			return
		}
		j := req.Job
		if req.IncludeHidden && len(j.Paths) == 0 || len(j.Paths) == 0 && j.Text == "" || len(j.Paths) > 128 || len(j.Text) > 1<<20 || len(j.Paths) > 0 && j.Text != "" {
			http.Error(w, "invalid sources", 400)
			return
		}
		d.mu.Lock()
		paired, ok := d.data.Peers[j.Peer]
		d.mu.Unlock()
		if !ok {
			http.Error(w, "unknown peer", 400)
			return
		}
		if j.TargetFingerprint != "" && j.TargetFingerprint != paired.Fingerprint {
			http.Error(w, "paired device identity changed", http.StatusConflict)
			return
		}
		j.ID = random()
		j.Spooled = false
		j.Status = "queued"
		j.Attempts = 0
		j.Error = ""
		j.Next = time.Now()
		j.Created = j.Next
		j.Expires = nil
		j.Files = nil
		if len(j.Paths) > 0 {
			j.Kind = "file"
			for _, p := range j.Paths {
				abs, e := filepath.Abs(p)
				if e != nil {
					http.Error(w, "invalid source", 400)
					return
				}
				info, err := os.Lstat(abs)
				if err != nil {
					http.Error(w, "missing source", 400)
					return
				}
				e = filepath.WalkDir(abs, func(path string, f os.DirEntry, e error) error {
					if e != nil {
						return e
					}
					if !req.IncludeHidden && path != abs && strings.HasPrefix(f.Name(), ".") {
						if f.IsDir() {
							return filepath.SkipDir
						}
						return nil
					}
					if f.IsDir() {
						return nil
					}
					if f.Type()&os.ModeSymlink != 0 || len(j.Files) >= 10000 {
						return errors.New("unsupported source")
					}
					n := filepath.Base(path)
					if !safeName(n) {
						return errors.New("invalid filename")
					}
					i, e := f.Info()
					if e != nil || !i.Mode().IsRegular() {
						return errors.New("not a regular file")
					}
					rel := ""
					if info.IsDir() {
						r, e := filepath.Rel(abs, path)
						if e != nil {
							return e
						}
						rel = filepath.ToSlash(filepath.Join(filepath.Base(abs), r))
						if !safeRelative(rel) {
							return errors.New("invalid relative path")
						}
					}
					j.Files = append(j.Files, File{Path: path, Name: n, Relative: rel, Size: i.Size(), Digest: strconv.FormatInt(i.ModTime().UnixNano(), 10)})
					return nil
				})
				if e != nil {
					http.Error(w, e.Error(), 400)
					return
				}
			}
			if len(j.Files) == 0 {
				http.Error(w, "no regular files", 400)
				return
			}
		} else {
			switch j.Kind {
			case "clipboard", "url", "text":
			default:
				j.Kind = "text"
			}
			p := filepath.Join(d.dir, ".partial", "out-"+j.ID)
			if e := atomic(p, []byte(j.Text)); e != nil {
				http.Error(w, "could not stage text", 500)
				return
			}
			j.Files = []File{{Path: p, Name: j.Kind + ".txt", Size: int64(len(j.Text))}}
			j.Text = ""
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		current, ok := d.data.Peers[j.Peer]
		if len(d.data.Queue) >= 512 {
			for i, v := range d.data.Queue {
				if v.terminal() && d.jobCancels[v.ID] == nil {
					if v.Kind != "file" && len(v.Files) > 0 {
						_ = os.Remove(v.Files[0].Path)
					}
					if v.Spooled {
						d.removeSpool(v.ID)
					}
					d.data.Queue = append(d.data.Queue[:i], d.data.Queue[i+1:]...)
					break
				}
			}
		}
		if !ok || current.Fingerprint != paired.Fingerprint || len(d.data.Queue) >= 512 {
			if j.Kind != "file" {
				_ = os.Remove(j.Files[0].Path)
			}
			http.Error(w, "peer unavailable or queue full", 400)
			return
		}
		j.TargetFingerprint = paired.Fingerprint
		d.data.Queue = append(d.data.Queue, j)
		if e := d.save(); e != nil {
			d.data.Queue = d.data.Queue[:len(d.data.Queue)-1]
			if j.Kind != "file" {
				_ = os.Remove(j.Files[0].Path)
			}
			http.Error(w, "could not save queue", 500)
			return
		}
		w.WriteHeader(202)
		emit(w, j)
	default:
		http.NotFound(w, r)
	}
}
func (d *daemon) work(ctx context.Context) {
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		d.mu.Lock()
		now := time.Now()
		d.expireJobsLocked(now)
		idx := -1
		var j Job
		var p Peer
		var runCtx context.Context
		var finish context.CancelFunc
		var progress *transferProgress
		for i, v := range d.data.Queue {
			if v.Status == "queued" && !v.elapsed(now) && !now.Before(v.Next) {
				idx = i
				j = v
				p = d.data.Peers[v.Peer]
				if p.Fingerprint != v.TargetFingerprint {
					p = Peer{}
				}
				d.data.Queue[i].Status = "sending"
				runCtx, finish = context.WithCancel(ctx)
				d.jobCancels[v.ID] = finish
				progress = newTransferProgress(j)
				d.outbound = progress
				break
			}
		}
		d.mu.Unlock()
		if idx < 0 {
			continue
		}
		e := errors.New("peer revoked")
		success := ""
		if p.Address != "" {
			seen := map[string]bool{}
			for _, ep := range append([]string{p.Address}, p.Endpoints...) {
				if seen[ep] {
					continue
				}
				seen[ep] = true
				route := p
				route.Address = ep
				e = d.send(runCtx, j, route, progress)
				if e == nil {
					success = ep
					break
				}
				if runCtx.Err() != nil {
					break
				}
			}
		}
		finish()
		d.mu.Lock()
		delete(d.jobCancels, j.ID)
		d.outbound = nil
		for idx = 0; idx < len(d.data.Queue) && d.data.Queue[idx].ID != j.ID; idx++ {
		}
		if idx >= len(d.data.Queue) {
			d.mu.Unlock()
			continue
		}
		v := &d.data.Queue[idx]
		if v.Status == "cancelled" || v.Status == "paused" {
			d.mu.Unlock()
			continue
		}
		if e == nil {
			if current, ok := d.data.Peers[p.Name]; ok && current.Fingerprint == p.Fingerprint && current.Address == p.Address && success != current.Address {
				fallback := []string{current.Address}
				for _, ep := range current.Endpoints {
					if ep != success && ep != current.Address {
						fallback = append(fallback, ep)
					}
				}
				current.Address = success
				current.Endpoints = fallback
				d.data.Peers[p.Name] = current
			}
			v.Status = "complete"
			v.Error = ""
			if v.Kind != "file" {
				_ = os.Remove(v.Files[0].Path)
			}
		} else {
			v.Attempts++
			v.Status = "queued"
			v.Error = e.Error()
			wait := v.Attempts
			if wait > 8 {
				wait = 8
			}
			v.Next = time.Now().Add(time.Second << wait)
			if v.Attempts >= 16 || p.Address == "" {
				v.Status = "failed"
			}
		}
		if err := d.save(); err == nil && v.Spooled && v.Status == "complete" {
			d.removeSpool(v.ID)
		}
		d.mu.Unlock()
	}
}
func (d *daemon) send(ctx context.Context, j Job, p Peer, progress *transferProgress) error {
	progress.newRoute()
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{d.cert}, InsecureSkipVerify: true, VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
		if e := validCert(raw); e != nil {
			return e
		}
		if fingerprint(raw[0]) != p.Fingerprint {
			return errors.New("paired certificate mismatch")
		}
		return nil
	}}
	t := &http.Transport{TLSClientConfig: cfg, DialContext: (&net.Dialer{Timeout: 4 * time.Second}).DialContext, TLSHandshakeTimeout: 6 * time.Second, ResponseHeaderTimeout: 30 * time.Second}
	defer t.CloseIdleConnections()
	c := &http.Client{Transport: t, Timeout: 50 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i, x := range j.Files {
		progress.preparing()
		if e := sendFile(ctx, c, p, j, i, x, progress); e != nil {
			return e
		}
		progress.acknowledge(x.Size)
	}
	return nil
}

// contextReader lets queue pause or shutdown interrupt the source digest
// pass before an outgoing HTTP request exists.
type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func sendFile(ctx context.Context, c *http.Client, p Peer, j Job, i int, x File, progress *transferProgress) error {
	info, e := os.Lstat(x.Path)
	if e != nil {
		return e
	}
	if !info.Mode().IsRegular() || info.Size() != x.Size || x.Digest != "" && strconv.FormatInt(info.ModTime().UnixNano(), 10) != x.Digest {
		return errors.New("source changed since queueing")
	}
	f, e := os.Open(x.Path)
	if e != nil {
		return e
	}
	defer f.Close()
	actual, e := f.Stat()
	if e != nil || !os.SameFile(info, actual) {
		return errors.New("source replaced")
	}
	h := sha256.New()
	if _, e = io.Copy(h, contextReader{ctx: ctx, Reader: io.LimitReader(f, x.Size)}); e != nil {
		return e
	}
	sum := hex.EncodeToString(h.Sum(nil))
	endpoint := peerURL(p.Address, "/peer/v1/"+j.ID+"-"+strconv.Itoa(i))
	makeReq := func(method string, body io.Reader) (*http.Request, error) {
		req, e := http.NewRequestWithContext(ctx, method, endpoint, body)
		if e != nil {
			return nil, e
		}
		req.Header.Set("X-File", hex.EncodeToString([]byte(x.Name)))
		if x.Relative != "" {
			req.Header.Set("X-Relative", hex.EncodeToString([]byte(x.Relative)))
		}
		req.Header.Set("X-SHA256", sum)
		req.Header.Set("X-Total", strconv.FormatInt(x.Size, 10))
		req.Header.Set("X-Kind", j.Kind)
		return req, nil
	}
	probe, e := makeReq("HEAD", nil)
	if e != nil {
		return e
	}
	head, e := c.Do(probe)
	if e != nil {
		return e
	}
	head.Body.Close()
	if head.StatusCode != 200 {
		return fmt.Errorf("receiver status %d", head.StatusCode)
	}
	if head.Header.Get("X-Complete") == "1" {
		return nil
	}
	offset, e := strconv.ParseInt(head.Header.Get("X-Offset"), 10, 64)
	if e != nil || offset < 0 || offset > x.Size {
		return errors.New("invalid resume position")
	}
	if _, e = f.Seek(offset, io.SeekStart); e != nil {
		return e
	}
	var body io.Reader = progress.streaming(io.LimitReader(f, x.Size-offset), x.Size, offset, time.Now())
	if x.Size == offset {
		body = http.NoBody
	}
	req, e := makeReq("PUT", body)
	if e != nil {
		return e
	}
	req.ContentLength = x.Size - offset
	req.Header.Set("X-Offset", strconv.FormatInt(offset, 10))
	res, e := c.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 201 && res.StatusCode != 200 {
		return fmt.Errorf("receiver status %d", res.StatusCode)
	}
	return nil
}
func (d *daemon) receive(w http.ResponseWriter, r *http.Request) {
	if (r.Method != "PUT" && r.Method != "HEAD") || !strings.HasPrefix(r.URL.Path, "/peer/v1/") || r.TLS == nil || len(r.TLS.PeerCertificates) != 1 {
		http.NotFound(w, r)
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
	p, ok := d.peerByFingerprint(fp)
	if !ok {
		http.Error(w, "revoked", 403)
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/peer/v1/")
	a, b, cut := strings.Cut(id, "-")
	raw, e := hex.DecodeString(a)
	n, en := strconv.Atoi(b)
	name, ne := hex.DecodeString(r.Header.Get("X-File"))
	sum, se := hex.DecodeString(r.Header.Get("X-SHA256"))
	kind := r.Header.Get("X-Kind")
	total, te := strconv.ParseInt(r.Header.Get("X-Total"), 10, 64)
	if !cut || e != nil || len(raw) != 32 || en != nil || n < 0 || n >= 10000 || strconv.Itoa(n) != b || ne != nil || !safeName(string(name)) || se != nil || len(sum) != 32 || te != nil || total < 0 || kind != "file" && kind != "text" && kind != "clipboard" && kind != "url" || kind != "file" && total > 1<<20 {
		http.Error(w, "invalid metadata", 400)
		return
	}
	if !p.allows(kind) {
		http.Error(w, "peer permission denied", 403)
		return
	}
	final := filepath.Join("inbox", fp, id, string(name))
	if encoded := r.Header.Get("X-Relative"); encoded != "" {
		rel, re := hex.DecodeString(encoded)
		if re != nil || !safeRelative(string(rel)) || filepath.Base(string(rel)) != string(name) || kind != "file" {
			http.Error(w, "invalid relative path", 400)
			return
		}
		final = filepath.Join("inbox", fp, a+"-tree", filepath.FromSlash(string(rel)))
	}
	transferKey := fp + "-" + id
	isSame := func(it Item) bool {
		return it.TransferKey == transferKey && it.Path == final && it.Digest == hex.EncodeToString(sum) && it.Size == total && it.Kind == kind
	}
	d.mu.Lock()
	for _, item := range d.data.Inbox {
		if item.Path == final || item.TransferKey == transferKey {
			same := isSame(item)
			d.mu.Unlock()
			if same {
				if fi, e := d.root.Lstat(final); e == nil && fi.Mode().IsRegular() && fi.Size() == total {
					w.Header().Set("X-Complete", "1")
					w.WriteHeader(200)
					return
				}
			}
			http.Error(w, "existing or conflicting completed transfer", 409)
			return
		}
	}
	if len(d.data.Inbox) >= 10000 {
		d.mu.Unlock()
		http.Error(w, "inbox full", 507)
		return
	}
	d.mu.Unlock()
	temp := filepath.Join(".partial", fp+"-"+id)
	digestPath := temp + ".digest"
	d.mu.Lock()
	if _, exists := d.active[temp]; exists {
		d.mu.Unlock()
		http.Error(w, "transfer already active", 409)
		return
	}
	if _, e := d.root.Stat(temp); os.IsNotExist(e) && r.Method == "PUT" {
		entries, ee := os.ReadDir(filepath.Join(d.dir, ".partial"))
		if ee != nil {
			d.mu.Unlock()
			http.Error(w, "staging unavailable", 507)
			return
		}
		count := len(d.active)
		for _, ent := range entries {
			if !strings.HasSuffix(ent.Name(), ".digest") {
				continue
			}
			info, es := ent.Info()
			base := filepath.Join(".partial", strings.TrimSuffix(ent.Name(), ".digest"))
			_, working := d.active[base]
			if es == nil && !working && time.Since(info.ModTime()) > 72*time.Hour {
				// Remove the manifest last so an interrupted cleanup cannot orphan content.
				if e := d.root.Remove(base); e == nil || os.IsNotExist(e) {
					_ = d.root.Remove(filepath.Join(".partial", ent.Name()))
					continue
				}
			}
			count++
		}
		if count >= 64 {
			d.mu.Unlock()
			http.Error(w, "partial capacity reached", 507)
			return
		}
	}
	d.active[temp] = struct{}{}
	d.mu.Unlock()
	defer func() { d.mu.Lock(); delete(d.active, temp); d.mu.Unlock() }()
	manifest := r.Header.Get("X-SHA256") + ":" + r.Header.Get("X-Total") + ":" + r.Header.Get("X-File") + ":" + r.Header.Get("X-Relative") + ":" + kind
	read, e := d.root.Open(digestPath)
	if e == nil {
		previous, er := io.ReadAll(io.LimitReader(read, 4096))
		read.Close()
		if er != nil || string(previous) != manifest {
			http.Error(w, "conflicting resume metadata", 409)
			return
		}
	} else if !os.IsNotExist(e) {
		http.Error(w, "resume metadata unavailable", 507)
		return
	}
	size := int64(0)
	if info, e := d.root.Stat(temp); e == nil {
		if !info.Mode().IsRegular() || info.Size() > total {
			http.Error(w, "bad staged file", 409)
			return
		}
		size = info.Size()
	} else if !os.IsNotExist(e) {
		http.Error(w, "staging unavailable", 507)
		return
	}
	if r.Method == "HEAD" {
		w.Header().Set("X-Offset", strconv.FormatInt(size, 10))
		w.WriteHeader(200)
		return
	}
	offset, oe := strconv.ParseInt(r.Header.Get("X-Offset"), 10, 64)
	if oe != nil || offset != size || r.ContentLength != total-size {
		http.Error(w, "invalid resume position", 409)
		return
	}
	if read == nil {
		mf, me := d.root.OpenFile(digestPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if me == nil {
			_, me = mf.WriteString(manifest)
			if me == nil {
				me = mf.Sync()
			}
			mc := mf.Close()
			if me == nil {
				me = mc
			}
		}
		if me != nil {
			http.Error(w, "resume metadata storage failed", 507)
			return
		}
	}
	f, e := d.root.OpenFile(temp, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		http.Error(w, "staging unavailable", 507)
		return
	}
	got, e := io.Copy(f, io.LimitReader(r.Body, total-size))
	syncErr := f.Sync()
	c := f.Close()
	if e != nil || syncErr != nil || c != nil || got != total-size {
		http.Error(w, "incomplete transfer", 422)
		return
	}
	stagedHash, e := d.root.Open(temp)
	if e != nil {
		http.Error(w, "staged file unavailable", 507)
		return
	}
	h := sha256.New()
	hashed, e := io.Copy(h, stagedHash)
	stagedHash.Close()
	if e != nil || hashed != total || subtle.ConstantTimeCompare(sum, h.Sum(nil)) != 1 {
		_ = d.root.Remove(temp)
		_ = d.root.Remove(digestPath)
		http.Error(w, "transfer failed verification", 422)
		return
	}
	got = total
	d.mu.Lock()
	defer d.mu.Unlock()
	if r.Context().Err() != nil {
		http.Error(w, "transfer cancelled", 408)
		return
	}
	current, still := d.data.Peers[p.Name]
	if !still || current.Fingerprint != fp || !current.allows(kind) {
		http.Error(w, "revoked", 403)
		return
	}
	for _, it := range d.data.Inbox {
		if it.Path == final || it.TransferKey == transferKey {
			if isSame(it) {
				w.WriteHeader(200)
			} else {
				http.Error(w, "conflicting transfer", 409)
			}
			return
		}
	}
	if len(d.data.Inbox) >= 10000 {
		http.Error(w, "inbox full", 507)
		return
	}
	pp := filepath.Join("inbox", fp)
	if e = d.root.MkdirAll(pp, 0700); e != nil && !os.IsExist(e) {
		http.Error(w, "recipient storage unavailable", 507)
		return
	}
	pp = filepath.Dir(final)
	if e = d.root.MkdirAll(pp, 0700); e != nil && !os.IsExist(e) {
		http.Error(w, "recipient storage unavailable", 507)
		return
	}
	// An interrupted publish may have linked the staged inode before committing
	// the inbox record. Recover only that exact verified inode, never replace.
	if e = d.root.Link(temp, final); e != nil {
		staged, sErr := d.root.Lstat(temp)
		existing, xErr := d.root.Lstat(final)
		if sErr != nil || xErr != nil || !staged.Mode().IsRegular() || !existing.Mode().IsRegular() || !os.SameFile(staged, existing) {
			http.Error(w, "unavailable or existing destination", 409)
			return
		}
	}
	d.data.Inbox = append(d.data.Inbox, Item{TransferKey: transferKey, Digest: hex.EncodeToString(sum), Name: string(name), Path: final, Kind: kind, Size: got, Sender: p.Name, Received: time.Now()})
	if e = d.save(); e != nil {
		d.data.Inbox = d.data.Inbox[:len(d.data.Inbox)-1]
		_ = d.root.Remove(final)
		http.Error(w, "publish failed", 507)
		return
	}
	_ = d.root.Remove(temp)
	_ = d.root.Remove(digestPath)
	w.WriteHeader(201)
}
