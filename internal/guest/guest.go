// Package guest serves one temporary page for a phone without MeDrop: it can
// download the offered files and send files back from its own browser.
//
// The page is plain HTTP, because a self-signed certificate makes a phone show
// a frightening warning. What that means:
//
//   - The key is the part of the link after "#", which a browser never sends.
//     File contents and names are encrypted and checked with it, so somebody
//     on the same Wi-Fi who only listens cannot read or change them. They can
//     still see that a transfer happens, how big it is and between which two
//     addresses.
//   - Somebody who can actively intercept the Wi-Fi can replace the page itself
//     before it reaches the phone, and a replaced page can read the key. No
//     script served over plain HTTP can prevent that.
package guest

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"deviceshare/internal/browser"
)

const (
	// MaxFileSize bounds one file in either direction.
	MaxFileSize = 2 << 30
	// MaxFiles bounds the offered files and one upload.
	MaxFiles = 100
	// IdleTimeout closes a page nobody is using.
	IdleTimeout = 10 * time.Minute
	// briefTimeout closes a page a tap opened and nobody looked at.
	briefTimeout = time.Minute

	// TapPath marks a link that came from touching two phones.
	TapPath = "/medrop"

	chunkSize   = 1 << 20
	maxMessage  = chunkSize + 64<<10
	maxNameSize = 1024
	maxPreviews = 12
	maxPreview  = 16 << 10
	// maxPhones bounds the browsers one shared page serves. A download keeps
	// three requests going, so each needs that many connections and one spare.
	maxPhones   = 16
	maxConns    = 4 * maxPhones
	maxPerIP    = 8
	replayWidth = 256
)

// File is a name and size, as shown to a person.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Receiver asks the person at this computer and stores what they accept.
type Receiver interface {
	Offer(phone string, files []File) (Batch, error)
}

// Batch is one set of files the phone wants to send.
type Batch interface {
	State() string // "waiting", "accepted" or "declined"
	Create(file int) (Sink, error)
	Close()
}

// Sink takes the bytes of one file. Nothing is visible before Commit.
type Sink interface {
	io.Writer
	Commit() error
	Abort()
}

// Options describe one page.
type Options struct {
	IP       string   // the private address to serve on
	Computer string   // whose computer this is
	Files    []string // regular files to offer; may be empty
	Receive  Receiver
	Preview  func(path string) []byte // a small JPEG, or nil
	Online   func() bool              // false once the network is gone
	Idle     time.Duration            // IdleTimeout when zero
	Changed  func()                   // somebody opened the page or a download moved
	Shared   bool                     // several browsers may use the link, not just the first
	Brief    bool                     // close soon if nobody opens it and no file is added
}

// Phone is one browser using the page, and the download it last asked for.
type Phone struct {
	Name    string `json:"name"`
	File    string `json:"file,omitempty"`
	Percent int    `json:"percent,omitempty"` // handed to the browser, not known to be saved
	Sent    int    `json:"sent,omitempty"`    // different files handed over in full
}

type offered struct {
	File
	path string
	info os.FileInfo
}

// Request is the head of a message from the page.
type Request struct {
	Client string `json:"c"`
	Seq    uint64 `json:"n"`
	Op     string `json:"op"`
	File   int    `json:"f,omitempty"`
	Offset int64  `json:"o,omitempty"`
	Upload string `json:"u,omitempty"`
	Files  []File `json:"files,omitempty"`
}

// Reply is the head of an answer. Error is empty when it worked.
type Reply struct {
	Error    string      `json:"e,omitempty"`
	Computer string      `json:"computer,omitempty"`
	Chunk    int         `json:"chunk,omitempty"`
	MaxSize  int64       `json:"max,omitempty"`
	Files    []ReplyFile `json:"files,omitempty"`
	Upload   string      `json:"u,omitempty"`
	State    string      `json:"state,omitempty"`
	Count    int         `json:"count,omitempty"` // files offered now
	Offset   int64       `json:"o,omitempty"`
}

// ReplyFile is one offered file.
type ReplyFile struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Preview []byte `json:"preview,omitempty"`
}

type upload struct {
	id    string
	files []File
	batch Batch
	// The fields below are guarded by Server.writing.
	sink    Sink
	next    int   // file now being written
	written int64 // bytes of it so far
	closed  bool
}

// visitor is one browser holding the link. Server.mu guards it.
type visitor struct {
	name      string
	highest   uint64
	seen      map[uint64]bool
	current   *upload
	finished  string // the last upload that arrived whole
	lastOffer time.Time
	file      int // being downloaded, once got is set
	got       int64
	sent      map[int]bool // files handed over in full
}

// Server is one open page.
type Server struct {
	options Options
	aead    cipher.AEAD
	url     string
	host    string
	http    *http.Server
	done    chan struct{}
	watched chan struct{} // closed once nothing watches the network any more

	previewing sync.Mutex
	previews   [][]byte

	writing sync.Mutex // one upload write at a time

	mu       sync.Mutex
	closed   bool
	lastUse  time.Time
	files    []offered // only ever appended to
	visitors map[string]*visitor
	order    []string // visitors, first come first
	limits   map[string]*bucket

	offerGap time.Duration             // tests shorten it
	tamper   func(op string, b []byte) // tests damage replies with it
}

// check describes the files to offer, or says why one cannot be.
func check(paths []string) ([]offered, error) {
	if len(paths) > MaxFiles {
		return nil, errors.New("choose at most 100 files")
	}
	files := make([]offered, 0, len(paths))
	for _, path := range paths {
		name := filepath.Base(path)
		info, err := os.Lstat(path)
		switch {
		case err != nil:
			return nil, errors.New("cannot open " + name)
		case info.IsDir():
			return nil, errors.New(name + " is a folder; choose files")
		case !info.Mode().IsRegular():
			return nil, errors.New(name + " is not a regular file")
		case info.Size() > MaxFileSize:
			return nil, errors.New(name + " is over 2 GB, too big for a browser")
		}
		if !utf8.ValidString(name) {
			name = strings.ToValidUTF8(name, "_")
		}
		files = append(files, offered{File: File{Name: name, Size: info.Size()}, path: path, info: info})
	}
	return files, nil
}

// Add offers more files on the open page; a browser already on it sees them.
func (s *Server) Add(paths []string) error {
	files, err := check(paths)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return errors.New("the page is closed")
	case len(s.files)+len(files) > MaxFiles:
		return errors.New("choose at most 100 files")
	}
	s.files = append(s.files, files...)
	s.lastUse = time.Now()
	return nil
}

func (s *Server) offered() []offered {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files
}

// Open checks the files and starts serving.
func Open(o Options) (*Server, error) {
	if o.Receive == nil {
		return nil, errors.New("receiving is unavailable")
	}
	if o.Idle <= 0 {
		o.Idle = IdleTimeout
	}
	files, err := check(o.Files)
	if err != nil {
		return nil, err
	}
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", net.JoinHostPort(o.IP, "0"))
	if err != nil {
		return nil, errors.New("cannot open a page on this network")
	}
	s := &Server{
		options: o, aead: aead, files: files, host: l.Addr().String(), done: make(chan struct{}), watched: make(chan struct{}),
		lastUse: time.Now(), visitors: map[string]*visitor{}, limits: map[string]*bucket{}, offerGap: 2 * time.Second,
	}
	s.url = "http://" + s.host + "/#" + fragment.EncodeToString(key)
	s.http = &http.Server{
		Handler:           http.HandlerFunc(s.serve),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      5 * time.Minute, // publishing a large upload takes a while
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(io.Discard, "", 0), // never write down who connected
	}
	go func() { _ = s.http.Serve(&limitedListener{Listener: l, open: map[string]int{}}) }()
	go s.watch()
	return s, nil
}

// URL is the link to show as a QR code. It carries the key.
func (s *Server) URL() string { return s.url }

// Expires is when the page closes if nothing more happens.
func (s *Server) Expires() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unopenedLocked() {
		return s.lastUse.Add(min(s.options.Idle, briefTimeout))
	}
	return s.lastUse.Add(s.options.Idle)
}

// Names lists the offered files.
func (s *Server) Names() []string {
	files := s.offered()
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Name
	}
	return out
}

// Unopened reports a page made by a tap that nobody opened or added to yet.
func (s *Server) Unopened() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unopenedLocked()
}

func (s *Server) unopenedLocked() bool {
	return s.options.Brief && len(s.visitors) == 0 && len(s.files) == 0
}

// Visited reports whether a browser with the key has opened the page.
func (s *Server) Visited() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.visitors) > 0
}

// Phones lists the browsers on the page, first come first.
func (s *Server) Phones() []Phone {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Phone, 0, len(s.order))
	for _, id := range s.order {
		v := s.visitors[id]
		p := Phone{Name: v.name, Sent: len(v.sent)}
		if v.got > 0 {
			p.File, p.Percent = s.files[v.file].Name, percent(v.got, s.files[v.file].Size)
		}
		out = append(out, p)
	}
	return out
}

func percent(got, size int64) int {
	if size <= 0 {
		return 100
	}
	return int(min(got, size) * 100 / size)
}

// Done is closed with the page.
func (s *Server) Done() <-chan struct{} { return s.done }

// Wait returns once a closed page no longer calls Online.
func (s *Server) Wait() { <-s.watched }

// Close stops serving and drops any unfinished upload.
func (s *Server) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	var unfinished []*upload
	for _, v := range s.visitors {
		unfinished = append(unfinished, v.current)
		v.current = nil
	}
	s.mu.Unlock()
	_ = s.http.Close()
	for _, u := range unfinished {
		s.drop(u)
	}
	close(s.done)
}

func (s *Server) watch() {
	defer close(s.watched)
	tick := time.NewTicker(min(time.Second, s.options.Idle/4))
	defer tick.Stop()
	for checked := time.Now(); ; {
		select {
		case <-s.done:
			return
		case now := <-tick.C:
			if !now.Before(s.Expires()) {
				s.Close()
				return
			}
			if s.options.Online != nil && now.Sub(checked) >= 2*time.Second {
				checked = now
				if !s.options.Online() {
					s.Close()
					return
				}
			}
		}
	}
}

func (s *Server) used() {
	s.mu.Lock()
	s.lastUse = time.Now()
	s.mu.Unlock()
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	browser.ShareHeaders(w)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.Host != s.host {
		http.Error(w, "wrong host", http.StatusForbidden)
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	switch {
	// TapPath is the same page. An installed MeDrop recognizes it on a tag.
	case (r.URL.Path == "/" || r.URL.Path == TapPath) && r.URL.RawQuery == "" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		if !s.allow(ip, 1) {
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Content-Security-Policy", pagePolicy)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	case r.URL.Path == "/api" && r.URL.RawQuery == "" && r.Method == http.MethodPost:
		s.api(w, r, ip)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) api(w http.ResponseWriter, r *http.Request, ip string) {
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+s.host {
		http.Error(w, "wrong origin", http.StatusForbidden)
		return
	}
	// Wrong codes use up an address's tokens; the right one uses none.
	if !s.allow(ip, 0) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	message, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		}
		return
	}
	var q Request
	body, err := open(s.aead, requestAAD, message, &q)
	if err != nil || len(q.Client) != 32 || !isHex(q.Client) || !s.fresh(q) {
		s.allow(ip, 1)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	reply, data := s.handle(q, body, r.UserAgent())
	out, err := seal(s.aead, replyAAD(q.Client, q.Seq), reply, data)
	if err != nil {
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	if s.tamper != nil {
		s.tamper(q.Op, out)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(out)
}

func isHex(v string) bool {
	_, err := hex.DecodeString(v)
	return err == nil
}

// room reports how many browsers may hold the link.
func (s *Server) room() int {
	if s.options.Shared {
		return maxPhones
	}
	return 1
}

// fresh refuses a request that was already seen. A browser that does not hold
// the link is let through so that handle can answer it.
func (s *Server) fresh(q Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.visitors[q.Client]
	if v == nil {
		return q.Seq != 0
	}
	if q.Seq == 0 || v.seen[q.Seq] || v.highest >= replayWidth && q.Seq <= v.highest-replayWidth {
		return false
	}
	v.seen[q.Seq] = true
	if q.Seq > v.highest {
		v.highest = q.Seq
		for n := range v.seen {
			if v.highest >= replayWidth && n <= v.highest-replayWidth {
				delete(v.seen, n)
			}
		}
	}
	return true
}

func (s *Server) changed() {
	if s.options.Changed != nil {
		s.options.Changed()
	}
}

func (s *Server) handle(q Request, body []byte, agent string) (Reply, []byte) {
	s.mu.Lock()
	v := s.visitors[q.Client]
	joined := v == nil && q.Op == "hello" && len(s.visitors) < s.room()
	// The first browser to show the key keeps the link, unless it is shared.
	if joined {
		v = &visitor{name: phoneKind(agent), highest: q.Seq, seen: map[uint64]bool{q.Seq: true}}
		s.visitors[q.Client] = v
		s.order = append(s.order, q.Client)
		s.lastUse = time.Now()
	}
	s.mu.Unlock()
	if joined {
		s.changed()
	}
	if v == nil {
		return Reply{Error: "inuse"}, nil
	}
	switch q.Op {
	case "hello":
		return s.hello(), nil
	case "get":
		return s.get(v, q)
	case "offer":
		return s.offer(v, q), nil
	case "state":
		if q.Upload == "" { // has anything been added?
			return Reply{Count: len(s.offered())}, nil
		}
		if u := s.upload(v, q.Upload); u != nil {
			return Reply{Upload: u.id, State: u.batch.State()}, nil
		}
		return Reply{Error: "gone"}, nil
	case "put":
		return s.put(v, q, body), nil
	case "cancel":
		if u := s.take(v, q.Upload); u != nil {
			s.drop(u)
			s.used()
		}
		return Reply{}, nil
	}
	return Reply{Error: "bad"}, nil
}

func (s *Server) hello() Reply {
	s.previewing.Lock()
	defer s.previewing.Unlock()
	files := s.offered()
	made := 0
	for _, p := range s.previews {
		if p != nil {
			made++
		}
	}
	for _, f := range files[len(s.previews):] {
		var small []byte
		if s.options.Preview != nil && made < maxPreviews {
			if p := s.options.Preview(f.path); len(p) > 0 && len(p) <= maxPreview {
				small = p
				made++
			}
		}
		s.previews = append(s.previews, small)
	}
	out := Reply{Computer: s.options.Computer, Chunk: chunkSize, MaxSize: MaxFileSize}
	for i, f := range files {
		out.Files = append(out.Files, ReplyFile{Name: f.Name, Size: f.Size, Preview: s.previews[i]})
	}
	return out
}

// get reads one piece of an offered file, refusing it once the file is no
// longer the one that was offered.
func (s *Server) get(v *visitor, q Request) (Reply, []byte) {
	files := s.offered()
	if q.File < 0 || q.File >= len(files) {
		return Reply{Error: "bad"}, nil
	}
	f := files[q.File]
	if q.Offset < 0 || q.Offset > f.Size {
		return Reply{Error: "bad"}, nil
	}
	same := func(now os.FileInfo, err error) bool {
		return err == nil && now.Mode().IsRegular() && os.SameFile(f.info, now) && now.Size() == f.Size && now.ModTime().Equal(f.info.ModTime())
	}
	// Look before opening: opening a pipe that replaced the file would hang.
	if !same(os.Lstat(f.path)) {
		return Reply{Error: "changed"}, nil
	}
	file, err := os.Open(f.path)
	if err != nil {
		return Reply{Error: "changed"}, nil
	}
	defer file.Close()
	data := make([]byte, min(chunkSize, f.Size-q.Offset))
	_, err = file.ReadAt(data, q.Offset)
	if err != nil && !(errors.Is(err, io.EOF) && len(data) == 0) || !same(file.Stat()) {
		return Reply{Error: "changed"}, nil
	}
	s.used()
	s.progress(v, q.File, q.Offset+int64(len(data)), f.Size)
	return Reply{Offset: q.Offset}, data
}

// progress notes how far a download got and reports each tenth of it.
func (s *Server) progress(v *visitor, file int, got, size int64) {
	s.mu.Lock()
	before := -1
	if v.got > 0 && v.file == file {
		before = percent(v.got, size) / 10
		got = max(got, v.got)
	}
	v.file, v.got = file, got
	if got >= size {
		if v.sent == nil {
			v.sent = map[int]bool{}
		}
		v.sent[file] = true
	}
	after := percent(got, size) / 10
	s.mu.Unlock()
	if got > 0 && after != before {
		s.changed()
	}
}

func (s *Server) offer(v *visitor, q Request) Reply {
	if len(q.Files) == 0 || len(q.Files) > MaxFiles {
		return Reply{Error: "many"}
	}
	for _, f := range q.Files {
		if f.Size < 0 || f.Size > MaxFileSize {
			return Reply{Error: "big"}
		}
		if f.Name == "" || len(f.Name) > maxNameSize || !utf8.ValidString(f.Name) {
			return Reply{Error: "bad"}
		}
	}
	s.mu.Lock()
	if time.Since(v.lastOffer) < s.offerGap {
		s.mu.Unlock()
		return Reply{Error: "busy"}
	}
	v.lastOffer = time.Now()
	previous := v.current
	v.current = nil
	s.mu.Unlock()
	s.drop(previous) // one question at a time from each phone
	batch, err := s.options.Receive.Offer(v.name, q.Files)
	if err != nil {
		return Reply{Error: "storage"}
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		batch.Close()
		return Reply{Error: "storage"}
	}
	u := &upload{id: hex.EncodeToString(id), files: q.Files, batch: batch}
	s.mu.Lock()
	stale := s.closed || v.current != nil
	if !stale {
		v.current = u
		s.lastUse = time.Now()
	}
	s.mu.Unlock()
	if stale {
		batch.Close()
		return Reply{Error: "busy"}
	}
	return Reply{Upload: u.id, State: batch.State()}
}

func (s *Server) upload(v *visitor, id string) *upload {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.current == nil || v.current.id != id {
		return nil
	}
	return v.current
}

func (s *Server) take(v *visitor, id string) *upload {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := v.current
	if u == nil || u.id != id {
		return nil
	}
	v.current = nil
	return u
}

func (s *Server) drop(u *upload) {
	if u == nil {
		return
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	u.closed = true
	if u.sink != nil {
		u.sink.Abort()
		u.sink = nil
	}
	u.batch.Close()
}

// put appends the next piece. Pieces arrive strictly in order, so a skipped one
// is refused and the reply says where to continue. A phone's connection can
// drop before the answer reaches it, and it then sends the piece again: the
// piece just taken is answered as taken, and not written twice.
func (s *Server) put(v *visitor, q Request, data []byte) Reply {
	u := s.upload(v, q.Upload)
	if u == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if q.Upload != "" && q.Upload == v.finished {
			return Reply{State: "done"}
		}
		return Reply{Error: "gone"}
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	if u.closed {
		return Reply{Error: "gone"}
	}
	if state := u.batch.State(); state != "accepted" {
		if u.sink != nil { // acceptance was withdrawn midway
			u.sink.Abort()
			u.sink = nil
		}
		return Reply{Error: state}
	}
	if end := q.Offset + int64(len(data)); len(data) > 0 && q.File == u.next && end == u.written ||
		q.File >= 0 && q.File == u.next-1 && end == u.files[q.File].Size {
		return Reply{Offset: end}
	}
	if q.File != u.next || q.File >= len(u.files) || q.Offset != u.written {
		return Reply{Error: "order", Offset: u.written}
	}
	size := u.files[q.File].Size
	if int64(len(data)) > size-u.written || len(data) == 0 && size != 0 {
		return Reply{Error: "bad"}
	}
	fail := func() Reply {
		if u.sink != nil {
			u.sink.Abort()
			u.sink = nil
		}
		u.written = 0
		if u.batch.State() == "declined" {
			return Reply{Error: "declined"}
		}
		return Reply{Error: "storage"}
	}
	if u.sink == nil {
		sink, err := u.batch.Create(q.File)
		if err != nil {
			return fail()
		}
		u.sink = sink
	}
	if _, err := u.sink.Write(data); err != nil {
		return fail()
	}
	u.written += int64(len(data))
	s.used()
	if u.written < size {
		return Reply{Offset: u.written}
	}
	err := u.sink.Commit()
	if err != nil {
		return fail()
	}
	u.sink = nil
	u.next, u.written = u.next+1, 0
	s.used()
	if u.next == len(u.files) {
		u.closed = true
		u.batch.Close()
		s.take(v, u.id)
		s.mu.Lock()
		v.finished = u.id
		s.mu.Unlock()
		return Reply{State: "done", Offset: size}
	}
	return Reply{Offset: size}
}

// phoneKind names the sender. The browser's word is only a label.
func phoneKind(agent string) string {
	switch {
	case strings.Contains(agent, "iPhone"):
		return "iPhone"
	case strings.Contains(agent, "iPad"):
		return "iPad"
	case strings.Contains(agent, "Android") && strings.Contains(agent, "Mobile"):
		return "Android phone"
	case strings.Contains(agent, "Android"):
		return "Android tablet"
	}
	return "Web browser"
}

type bucket struct {
	tokens float64
	at     time.Time
}

// allow takes cost tokens from an address: 40 at once, one more each second.
func (s *Server) allow(ip string, cost float64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	b := s.limits[ip]
	if b == nil {
		if len(s.limits) >= 256 {
			clear(s.limits)
		}
		b = &bucket{tokens: 40, at: now}
		s.limits[ip] = b
	}
	b.tokens, b.at = min(40, b.tokens+now.Sub(b.at).Seconds()), now
	if b.tokens < 1 {
		return false
	}
	b.tokens -= cost
	return true
}

// limitedListener bounds open connections, in all and per address.
type limitedListener struct {
	net.Listener
	mu    sync.Mutex
	open  map[string]int
	total int
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		ip, _, _ := net.SplitHostPort(c.RemoteAddr().String())
		l.mu.Lock()
		ok := l.total < maxConns && l.open[ip] < maxPerIP
		if ok {
			l.total++
			l.open[ip]++
		}
		l.mu.Unlock()
		if !ok {
			_ = c.Close()
			continue
		}
		return &limitedConn{Conn: c, release: sync.OnceFunc(func() {
			l.mu.Lock()
			defer l.mu.Unlock()
			l.total--
			if l.open[ip]--; l.open[ip] <= 0 {
				delete(l.open, ip)
			}
		})}, nil
	}
}

type limitedConn struct {
	net.Conn
	release func()
}

func (c *limitedConn) Close() error {
	c.release()
	return c.Conn.Close()
}
