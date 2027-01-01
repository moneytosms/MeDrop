package guest

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeReceiver struct {
	mu      sync.Mutex
	phone   string
	offered []File
	state   string // what a new batch answers
	got     map[int][]byte
	aborted int
	closed  int
	broken  bool          // writing fails, as on a full disk
	hold    chan struct{} // when set, writes wait for it
}

type fakeBatch struct{ r *fakeReceiver }

type fakeSink struct {
	r    *fakeReceiver
	file int
	buf  bytes.Buffer
}

func newFake() *fakeReceiver { return &fakeReceiver{state: "accepted", got: map[int][]byte{}} }

func (r *fakeReceiver) Offer(phone string, files []File) (Batch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.phone, r.offered = phone, files
	return &fakeBatch{r}, nil
}

func (r *fakeReceiver) set(change func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change()
}

func (r *fakeReceiver) read(i int) []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.got[i]
}

func (b *fakeBatch) State() string {
	b.r.mu.Lock()
	defer b.r.mu.Unlock()
	return b.r.state
}
func (b *fakeBatch) Close() { b.r.set(func() { b.r.closed++ }) }
func (b *fakeBatch) Create(file int) (Sink, error) {
	return &fakeSink{r: b.r, file: file}, nil
}
func (s *fakeSink) Write(p []byte) (int, error) {
	s.r.mu.Lock()
	hold, broken := s.r.hold, s.r.broken
	s.r.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if broken {
		return 0, errors.New("disk full")
	}
	return s.buf.Write(p)
}
func (s *fakeSink) Commit() error {
	s.r.set(func() { s.r.got[s.file] = bytes.Clone(s.buf.Bytes()) })
	return nil
}
func (s *fakeSink) Abort() { s.r.set(func() { s.r.aborted++ }) }

func open1(t *testing.T, o Options) *Server {
	t.Helper()
	if o.IP == "" {
		o.IP = "127.0.0.1"
	}
	if o.Receive == nil {
		o.Receive = newFake()
	}
	s, err := Open(o)
	if err != nil {
		t.Fatal(err)
	}
	s.offerGap = 0
	t.Cleanup(s.Close)
	return s
}

func write(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i>>9)
	}
	return b
}

func post(t *testing.T, s *Server, body []byte) (int, []byte) {
	t.Helper()
	u, _ := url.Parse(s.URL())
	res, err := http.Post("http://"+u.Host+"/api", "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out
}

func phone(t *testing.T, s *Server, id string) *Client {
	t.Helper()
	u, _ := url.Parse(s.URL())
	c, err := NewClient(u.Fragment, strings.Repeat(id, 32))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func call(t *testing.T, s *Server, c *Client, q Request, data []byte) (Reply, []byte) {
	t.Helper()
	body, err := c.Seal(q, data)
	if err != nil {
		t.Fatal(err)
	}
	code, out := post(t, s, body)
	if code != 200 {
		t.Fatalf("%s: %d %s", q.Op, code, out)
	}
	r, got, err := c.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	return r, got
}

func hello(t *testing.T, s *Server) (*Client, Reply) {
	t.Helper()
	c := phone(t, s, "a")
	r, _ := call(t, s, c, Request{Op: "hello"}, nil)
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	return c, r
}

func fetch(t *testing.T, s *Server, c *Client, file int, size int64) ([]byte, string) {
	t.Helper()
	var all []byte
	for {
		r, data := call(t, s, c, Request{Op: "get", File: file, Offset: int64(len(all))}, nil)
		if r.Error != "" {
			return all, r.Error
		}
		all = append(all, data...)
		if int64(len(all)) >= size {
			return all, ""
		}
	}
}

func TestDownloadMatchesAndOddNamesSurvive(t *testing.T) {
	big := pattern(3*chunkSize + 17)
	names := []string{"big.bin", "empty", "r\u00e9sum\u00e9 #1 (\"final\") <b>.pdf", "\u202egpj.exe"}
	if runtime.GOOS == "windows" { // no such file names there
		names[2] = "r\u00e9sum\u00e9 #1 ('final') &b;.pdf"
	}
	contents := [][]byte{big, nil, []byte("x"), []byte("y")}
	var paths []string
	for i, n := range names {
		paths = append(paths, write(t, n, contents[i]))
	}
	s := open1(t, Options{Files: paths, Computer: "Desk"})
	if s.Visited() {
		t.Fatal("visited before anyone came")
	}
	c, r := hello(t, s)
	if !s.Visited() || r.Computer != "Desk" || len(r.Files) != 4 {
		t.Fatalf("%+v", r)
	}
	for i, f := range r.Files {
		got, problem := fetch(t, s, c, i, f.Size)
		if f.Name != names[i] || problem != "" || sha256.Sum256(got) != sha256.Sum256(contents[i]) {
			t.Fatalf("%q: %q, %d bytes", f.Name, problem, len(got))
		}
	}
	for _, q := range []Request{{Op: "get", File: 4}, {Op: "get", File: -1}, {Op: "get", Offset: int64(len(big)) + 1}, {Op: "get", Offset: -1}, {Op: "shell"}} {
		if r, data := call(t, s, c, q, nil); r.Error != "bad" || len(data) != 0 {
			t.Fatalf("%+v: %+v", q, r)
		}
	}
}

func TestChangedOrDeletedFilesAreRefused(t *testing.T) {
	for name, change := range map[string]func(string) error{
		"rewritten": func(p string) error {
			if err := os.WriteFile(p, []byte("BBBB"), 0600); err != nil {
				return err
			}
			return os.Chtimes(p, time.Now(), time.Now().Add(time.Hour))
		},
		"grown":   func(p string) error { return os.WriteFile(p, []byte("AAAAAAAA"), 0600) },
		"deleted": os.Remove,
		"swapped": func(p string) error {
			other := p + ".other"
			if err := os.WriteFile(other, []byte("AAAA"), 0600); err != nil {
				return err
			}
			if err := os.Remove(p); err != nil {
				return err
			}
			return os.Symlink(other, p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := write(t, "a", []byte("AAAA"))
			s := open1(t, Options{Files: []string{path}})
			c, _ := hello(t, s)
			if err := change(path); err != nil {
				t.Fatal(err)
			}
			if got, problem := fetch(t, s, c, 0, 4); problem != "changed" || len(got) != 0 {
				t.Fatalf("%q %q", got, problem)
			}
		})
	}
}

func TestSizeAndCountLimits(t *testing.T) {
	sparse := func(size int64) string {
		p := write(t, "huge", nil)
		if err := os.Truncate(p, size); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := Open(Options{IP: "127.0.0.1", Receive: newFake(), Files: []string{sparse(MaxFileSize + 1)}}); err == nil || !strings.Contains(err.Error(), "2 GB") {
		t.Fatal(err)
	}
	s := open1(t, Options{Files: []string{sparse(MaxFileSize)}})
	c, _ := hello(t, s)
	if r, data := call(t, s, c, Request{Op: "get", Offset: MaxFileSize - 5}, nil); r.Error != "" || len(data) != 5 {
		t.Fatalf("end of a 2 GB file: %+v %d", r, len(data))
	}
	many := make([]File, MaxFiles+1)
	for i := range many {
		many[i] = File{Name: "a", Size: 1}
	}
	for want, files := range map[string][]File{
		"many": many,
		"big":  {{Name: "a", Size: MaxFileSize + 1}},
		"bad":  {{Name: strings.Repeat("n", maxNameSize+1), Size: 1}},
	} {
		if r, _ := call(t, s, c, Request{Op: "offer", Files: files}, nil); r.Error != want {
			t.Fatalf("%s: %+v", want, r)
		}
	}
	for _, files := range [][]File{nil, {{Name: "", Size: 1}}, {{Name: "a", Size: -1}}} {
		if r, _ := call(t, s, c, Request{Op: "offer", Files: files}, nil); r.Error == "" {
			t.Fatalf("accepted %+v", files)
		}
	}
	if r, _ := call(t, s, c, Request{Op: "offer", Files: []File{{Name: "a", Size: MaxFileSize}}}, nil); r.Error != "" {
		t.Fatalf("2 GB upload refused: %+v", r)
	}
	if _, err := Open(Options{IP: "127.0.0.1", Receive: newFake(), Files: []string{t.TempDir()}}); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Fatal(err)
	}
	if _, err := Open(Options{IP: "127.0.0.1", Receive: newFake(), Files: make([]string, MaxFiles+1)}); err == nil {
		t.Fatal("too many offered")
	}
	// A request bigger than one piece is not even read.
	if code, _ := post(t, s, make([]byte, maxMessage+1)); code != http.StatusRequestEntityTooLarge {
		t.Fatal(code)
	}
}

func TestUploadRefusesWhatWasNotShown(t *testing.T) {
	r := newFake()
	s := open1(t, Options{Receive: r})
	c, _ := hello(t, s)
	offer := func() string {
		o, _ := call(t, s, c, Request{Op: "offer", Files: []File{{Name: "a", Size: 4}}}, nil)
		return o.Upload
	}
	id := offer()
	for _, q := range []struct {
		q    Request
		data string
		want string
	}{
		{Request{Op: "put", Upload: id}, "12345", "bad"},
		{Request{Op: "put", Upload: id}, "", "bad"},
		{Request{Op: "put", Upload: id, File: 1}, "1234", "order"},
		{Request{Op: "put", Upload: id, Offset: 2}, "34", "order"},
		{Request{Op: "put", Upload: "nope"}, "1234", "gone"},
	} {
		if got, _ := call(t, s, c, q.q, []byte(q.data)); got.Error != q.want {
			t.Fatalf("%+v: %+v", q.q, got)
		}
	}
	// A full disk ends the file and drops what was staged.
	r.set(func() { r.broken = true })
	if got, _ := call(t, s, c, Request{Op: "put", Upload: id}, []byte("12")); got.Error != "storage" || r.aborted != 1 {
		t.Fatalf("%+v %d", got, r.aborted)
	}
	r.set(func() { r.broken = false })
	// Declined while half way.
	call(t, s, c, Request{Op: "put", Upload: id}, []byte("12"))
	r.set(func() { r.state = "declined" })
	if got, _ := call(t, s, c, Request{Op: "put", Upload: id, Offset: 2}, []byte("34")); got.Error != "declined" || r.aborted != 2 || r.read(0) != nil {
		t.Fatalf("%+v %d", got, r.aborted)
	}
	// Closing the page drops a half sent file.
	r.set(func() { r.state = "accepted" })
	id = offer()
	call(t, s, c, Request{Op: "put", Upload: id}, []byte("12"))
	closed := r.closed
	s.Close()
	s.Wait()
	if r.aborted != 3 || r.closed != closed+1 {
		t.Fatalf("aborted %d closed %d", r.aborted, r.closed)
	}
}

// A lost answer makes the phone send a piece again; nothing is written twice.
func TestARepeatedPieceIsNotWrittenTwice(t *testing.T) {
	r := newFake()
	s := open1(t, Options{Receive: r})
	c := phone(t, s, "a")
	call(t, s, c, Request{Op: "hello"}, nil)
	offered, _ := call(t, s, c, Request{Op: "offer", Files: []File{{Name: "a", Size: 4}, {Name: "b", Size: 2}}}, nil)
	put := func(file int, offset int64, data string) Reply {
		got, _ := call(t, s, c, Request{Op: "put", Upload: offered.Upload, File: file, Offset: offset}, []byte(data))
		if got.Error != "" {
			t.Fatalf("file %d at %d: %+v", file, offset, got)
		}
		return got
	}
	for _, again := range []int{1, 2} {
		if got := put(0, 0, "12"); got.Offset != 2 {
			t.Fatalf("%d: %+v", again, got)
		}
	}
	put(0, 2, "34")
	put(0, 2, "34")
	if got := put(1, 0, "56"); got.State != "done" {
		t.Fatalf("%+v", got)
	}
	if got := put(1, 0, "56"); got.State != "done" {
		t.Fatalf("%+v", got)
	}
	if string(r.read(0)) != "1234" || string(r.read(1)) != "56" || r.closed != 1 {
		t.Fatalf("%q %q closed %d", r.read(0), r.read(1), r.closed)
	}
}

func TestQuestionsAreNotAskedInABurst(t *testing.T) {
	s := open1(t, Options{})
	s.offerGap = time.Hour
	c, _ := hello(t, s)
	files := []File{{Name: "a", Size: 1}}
	call(t, s, c, Request{Op: "offer", Files: files}, nil)
	if r, _ := call(t, s, c, Request{Op: "offer", Files: files}, nil); r.Error != "busy" {
		t.Fatalf("%+v", r)
	}
}

func TestOnlyTheFirstBrowserWithTheCode(t *testing.T) {
	s := open1(t, Options{Files: []string{write(t, "secret-name", []byte("secret-content"))}, Computer: "secret-computer"})

	// Without the code: nothing, and the link is not taken.
	stranger, _ := NewClient(base64.RawURLEncoding.EncodeToString(make([]byte, keySize)), strings.Repeat("c", 32))
	body, _ := stranger.Seal(Request{Op: "hello"}, nil)
	if code, out := post(t, s, body); code != 403 || s.Visited() || bytes.Contains(out, []byte("secret")) {
		t.Fatalf("%d %s", code, out)
	}
	for _, junk := range [][]byte{nil, []byte("hello"), make([]byte, 64)} {
		if code, _ := post(t, s, junk); code != 403 {
			t.Fatal(code)
		}
	}

	first := phone(t, s, "a")
	hi, err := first.Seal(Request{Op: "hello"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	code, out := post(t, s, hi)
	if code != 200 || bytes.Contains(hi, []byte("hello")) || bytes.Contains(out, []byte("secret")) {
		t.Fatalf("readable on the wire: %d", code)
	}
	if code, _ := post(t, s, hi); code != 403 {
		t.Fatalf("played back: %d", code)
	}
	second := phone(t, s, "b")
	for _, q := range []Request{{Op: "hello"}, {Op: "get"}, {Op: "offer", Files: []File{{Name: "a"}}}, {Op: "cancel"}} {
		if r, data := call(t, s, second, q, nil); r.Error != "inuse" || len(data) != 0 || r.Computer != "" {
			t.Fatalf("%s: %+v", q.Op, r)
		}
	}
	// The first one carries on, also after many requests.
	for range replayWidth + 20 {
		call(t, s, first, Request{Op: "state"}, nil)
	}
	if code, _ := post(t, s, hi); code != 403 {
		t.Fatalf("old request after the window moved: %d", code)
	}
}

func TestWrongCodesAreSlowedDown(t *testing.T) {
	s := open1(t, Options{})
	limited := 0
	for range 80 {
		if code, _ := post(t, s, make([]byte, 64)); code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited < 30 {
		t.Fatal("guessing is not slowed", limited)
	}
}

func TestPageHeadersAndNothingElse(t *testing.T) {
	s := open1(t, Options{Computer: "private-name"})
	u, _ := url.Parse(s.URL())
	base := "http://" + u.Host
	res, err := http.Get(base + "/")
	if err != nil {
		t.Fatal(err)
	}
	html, _ := io.ReadAll(res.Body)
	res.Body.Close()
	h := res.Header
	for header, want := range map[string]string{"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Referrer-Policy": "no-referrer"} {
		if h.Get(header) != want {
			t.Fatalf("%s = %q", header, h.Get(header))
		}
	}
	policy := h.Get("Content-Security-Policy")
	if strings.Contains(policy, "unsafe") || !strings.HasPrefix(policy, "default-src 'none'") || !strings.Contains(policy, "frame-ancestors 'none'") {
		t.Fatal(policy)
	}
	inline := regexp.MustCompile(`(?s)<(style|script)>(.*?)</(style|script)>`).FindAllSubmatch(html, -1)
	if len(inline) != 3 {
		t.Fatal("unexpected inline blocks", len(inline))
	}
	for _, m := range inline {
		sum := sha256.Sum256(m[2])
		if !strings.Contains(policy, base64.StdEncoding.EncodeToString(sum[:])) {
			t.Fatal("policy does not name an inline block")
		}
	}
	if len(html) > 80<<10 || bytes.Contains(html, []byte("private-name")) || regexp.MustCompile(`(src|href)=["']?(https?:)?//`).Match(bytes.Replace(html, []byte(`id="getapp" href="https://moneytosms.github.io/MeDrop/"`), nil, 1)) {
		t.Fatal("page too big, personal or loads from outside", len(html))
	}
	t.Log("page bytes:", len(html))
	for _, c := range []struct {
		method, path, host, origin string
		want                       int
	}{
		{"GET", "/favicon.ico", "", "", 404}, {"GET", "/api", "", "", 404}, {"GET", "/?x=1", "", "", 404},
		{"GET", "/web/page.js", "", "", 404}, {"GET", "/../go.mod", "", "", 404}, {"PUT", "/", "", "", 404},
		{"GET", "/", "evil.example", "", 403}, {"POST", "/api", "", "http://evil.example", 403},
	} {
		req, _ := http.NewRequest(c.method, base+c.path, strings.NewReader("x"))
		if c.host != "" {
			req.Host = c.host
		}
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		res, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != c.want {
			t.Fatalf("%s %s: %d", c.method, c.path, res.StatusCode)
		}
	}
}

func closedSoon(t *testing.T, s *Server, within time.Duration) {
	t.Helper()
	select {
	case <-s.Done():
	case <-time.After(within):
		t.Fatal("still open")
	}
	u, _ := url.Parse(s.URL())
	if c, err := net.DialTimeout("tcp", u.Host, time.Second); err == nil {
		c.Close()
		t.Fatal("still listening")
	}
}

func TestClosesWhenUnusedOrTheNetworkGoes(t *testing.T) {
	s := open1(t, Options{Idle: 400 * time.Millisecond, Files: []string{write(t, "a", []byte("abc"))}})
	c, _ := hello(t, s)
	for range 6 { // use keeps it open
		time.Sleep(150 * time.Millisecond)
		fetch(t, s, c, 0, 3)
	}
	// Asking how things stand is not use.
	stop := time.After(3 * time.Second)
	for open := true; open; {
		select {
		case <-s.Done():
			open = false
		case <-stop:
			t.Fatal("state checks kept the page open")
		case <-time.After(100 * time.Millisecond):
			body, _ := c.Seal(Request{Op: "state"}, nil)
			u, _ := url.Parse(s.URL())
			if res, err := http.Post("http://"+u.Host+"/api", "", bytes.NewReader(body)); err == nil {
				res.Body.Close()
			}
		}
	}
	closedSoon(t, s, time.Second)

	var online atomic.Bool
	online.Store(true)
	s = open1(t, Options{Online: online.Load})
	online.Store(false)
	closedSoon(t, s, 5*time.Second)
}

func TestConnectionsAreBounded(t *testing.T) {
	s := open1(t, Options{})
	u, _ := url.Parse(s.URL())
	var held []net.Conn
	defer func() {
		for _, c := range held {
			c.Close()
		}
	}()
	refused := 0
	for range maxPerIP + 4 {
		c, err := net.Dial("tcp", u.Host)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err := c.Read(make([]byte, 1)); errors.Is(err, io.EOF) {
			refused++
		}
	}
	if refused != 4 {
		t.Fatal("refused", refused)
	}
}

func TestPhoneKind(t *testing.T) {
	for agent, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)":      "iPhone",
		"Mozilla/5.0 (iPad; CPU OS 16_0)":               "iPad",
		"Mozilla/5.0 (Linux; Android 14) Mobile Safari": "Android phone",
		"Mozilla/5.0 (Linux; Android 14) Safari":        "Android tablet",
		"Mozilla/5.0 (Android 14; Mobile; rv:130.0)":    "Android phone",
		"<script>alert(1)</script>":                     "Web browser",
	} {
		if got := phoneKind(agent); got != want {
			t.Fatal(agent, got)
		}
	}
}

func TestSharedPageServesEveryPhoneAndNewFiles(t *testing.T) {
	first := write(t, "first.bin", pattern(100))
	s := open1(t, Options{Shared: true, Files: []string{first}})
	a, b := phone(t, s, "a"), phone(t, s, "b")
	for _, c := range []*Client{a, b} {
		if r, _ := call(t, s, c, Request{Op: "hello"}, nil); r.Error != "" || len(r.Files) != 1 {
			t.Fatalf("hello: %+v", r)
		}
	}
	// One phone's question does not withdraw the other's.
	offer := Request{Op: "offer", Files: []File{{Name: "x", Size: 1}}}
	ua, _ := call(t, s, a, offer, nil)
	call(t, s, b, offer, nil)
	if r, _ := call(t, s, a, Request{Op: "state", Upload: ua.Upload}, nil); r.Error != "" {
		t.Fatalf("first upload gone: %+v", r)
	}
	if r, _ := call(t, s, b, Request{Op: "state", Upload: ua.Upload}, nil); r.Error != "gone" {
		t.Fatalf("another phone reached it: %+v", r)
	}

	if err := s.Add([]string{write(t, "later.bin", pattern(10))}); err != nil {
		t.Fatal(err)
	}
	if r, _ := call(t, s, a, Request{Op: "state"}, nil); r.Count != 2 {
		t.Fatalf("count: %+v", r)
	}
	if r, _ := call(t, s, a, Request{Op: "hello"}, nil); len(r.Files) != 2 || r.Files[1].Name != "later.bin" {
		t.Fatalf("files: %+v", r.Files)
	}
	if got, e := fetch(t, s, b, 1, 10); e != "" || !bytes.Equal(got, pattern(10)) {
		t.Fatal("added file did not arrive", e)
	}
	phones := s.Phones()
	if len(phones) != 2 || phones[0].File != "" || phones[1].File != "later.bin" || phones[1].Percent != 100 ||
		phones[0].Sent != 0 || phones[1].Sent != 1 {
		t.Fatalf("phones: %+v", phones)
	}
}

func TestBriefPageClosesUnlessUsed(t *testing.T) {
	s := open1(t, Options{Shared: true, Brief: true})
	if left := time.Until(s.Expires()); left > briefTimeout {
		t.Fatal("an unopened page stays for", left)
	}
	hello(t, s)
	if left := time.Until(s.Expires()); left <= briefTimeout {
		t.Fatal("an opened page closes in", left)
	}
	s = open1(t, Options{Shared: true, Brief: true})
	if err := s.Add([]string{write(t, "a.bin", pattern(1))}); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(s.Expires()); left <= briefTimeout {
		t.Fatal("a page with a file closes in", left)
	}
}
