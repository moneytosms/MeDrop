package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type ClipboardPNGReview struct {
	Key     string    `json:"key"`
	Width   int       `json:"width"`
	Height  int       `json:"height"`
	Size    int       `json:"size"`
	Expires time.Time `json:"expires"`
}

type stagedPNGReview struct {
	summary   ClipboardPNGReview
	peer, pin string
	payload   []byte
	timer     *time.Timer
}

type App struct {
	daemon                      string
	startHidden                 bool // opened at login, into the menu bar
	startMu                     sync.Mutex
	approvalMu                  sync.Mutex
	fanoutMu                    sync.Mutex
	pngReviewMu                 sync.Mutex
	pngReview                   *stagedPNGReview
	pngSaveMu                   sync.Mutex
	pngOfferMu                  sync.Mutex
	pairImageMu                 sync.Mutex
	nativeQRMu                  sync.Mutex
	nativeQR                    *nativeQRLease
	historyMu                   sync.Mutex
	historySequence             uint64
	historyEntryIDs             map[string]string
	clip                        draftSourceSession
	quick                       bool
	fileOpenMu                  sync.Mutex
	fileOpens                   *fileOpenCollector
	initialSelectionRead        bool
	startupPaths                []string
	openInbox                   bool
	state                       string
	home                        string
	ctx                         context.Context
	background                  *requestWatcher
	quitRequested               atomic.Bool
	notificationsEnabled        atomic.Bool
	notificationMu              sync.Mutex
	notificationsReady          bool
	notificationPermissionAsked bool
	notificationsDenied         bool
	startedEngine               atomic.Bool
	wallpaper                   wallpaperState
}

func (a *App) Quit() {
	a.quitRequested.Store(true)
	wailsruntime.Quit(a.ctx)
}

type Overview struct {
	Status json.RawMessage `json:"status"`
	Peers  json.RawMessage `json:"peers"`
	Inbox  json.RawMessage `json:"inbox"`
	Queue  json.RawMessage `json:"queue"`
}

func defaultState() string {
	if s := os.Getenv("DEVICE_SHARE_STATE"); s != "" {
		return s
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "device-share")
	}
	return ""
}

type daemonHTTPError struct {
	Status int
	Detail string
}

func (e *daemonHTTPError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("daemon rejected the request (HTTP %d): %s", e.Status, e.Detail)
	}
	return fmt.Sprintf("daemon rejected the request (HTTP %d)", e.Status)
}

type requestOptions struct {
	timeout      time.Duration
	accept       map[int]bool
	replyLimit   int
	expectStatus int
}

// errorDetail keeps a bounded, single-line literal summary of a local daemon error.
func errorDetail(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return ""
	}
	var obj struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Error != "" {
		s = obj.Error
	}
	var b strings.Builder
	space := false
	for _, r := range s {
		if r == 0x7f || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			r = ' '
		}
		if unicode.IsSpace(r) {
			if b.Len() == 0 || space {
				continue
			}
			space = true
			b.WriteByte(' ')
			continue
		}
		space = false
		if b.Len()+utf8.RuneLen(r) > 240 {
			break
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func (a *App) request(ctx context.Context, method, route string, payload any, result any) error {
	return a.call(ctx, method, route, payload, result, requestOptions{})
}

func (a *App) loopbackControl() (string, string, error) {
	if a.state == "" {
		return "", "", errors.New("select the daemon state directory")
	}
	rawAddr, err := os.ReadFile(filepath.Join(a.state, "control.addr"))
	if err != nil {
		return "", "", errors.New("local daemon could not be reached; check the state directory and start the daemon")
	}
	addr := strings.TrimSpace(string(rawAddr))
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", "", errors.New("invalid local daemon address")
	}
	ip := net.ParseIP(host)
	p, err := strconv.Atoi(port)
	if ip == nil || !ip.IsLoopback() || err != nil || p < 1 || p > 65535 {
		return "", "", errors.New("refusing a non-loopback daemon address")
	}
	t, err := os.ReadFile(filepath.Join(a.state, "control.token"))
	if err != nil {
		return "", "", errors.New("cannot read the local daemon credential")
	}
	token := strings.TrimSpace(string(t))
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", "", errors.New("invalid local daemon credential")
	}
	return addr, token, nil
}

func (a *App) call(ctx context.Context, method, route string, payload any, result any, opts requestOptions) error {
	addr, token, err := a.loopbackControl()
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+addr+"/v1/"+route, body)
	if err != nil {
		return errors.New("cannot construct daemon request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	timeout := opts.timeout
	if timeout <= 0 {
		timeout = 4 * time.Second
	}
	client := http.Client{
		Timeout:       timeout,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		if method == http.MethodPost && route == "send" {
			return errors.New("the daemon did not confirm this send; check the queue before retrying")
		}
		return errors.New("local daemon did not respond")
	}
	defer resp.Body.Close()
	accepted := resp.StatusCode >= 200 && resp.StatusCode < 300 || opts.accept != nil && opts.accept[resp.StatusCode]
	if opts.expectStatus != 0 {
		accepted = resp.StatusCode == opts.expectStatus
	}
	if !accepted {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &daemonHTTPError{Status: resp.StatusCode, Detail: errorDetail(raw)}
	}
	if result == nil {
		return nil
	}
	limit := opts.replyLimit
	if limit <= 0 {
		limit = 2 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return errors.New("cannot read daemon response")
	}
	if len(raw) > limit {
		return errors.New("daemon response exceeded size limit")
	}
	if err := json.Unmarshal(raw, result); err != nil {
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return &daemonHTTPError{Status: resp.StatusCode, Detail: errorDetail(raw)}
		}
		return errors.New("invalid daemon response")
	}
	return nil
}

func (a *App) Snapshot() (Overview, error) {
	var o Overview
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, r := range []struct {
		k   string
		out *json.RawMessage
	}{
		{"status", &o.Status}, {"peers", &o.Peers}, {"inbox", &o.Inbox}, {"queue", &o.Queue},
	} {
		if err := a.request(ctx, http.MethodGet, r.k, nil, r.out); err != nil {
			return Overview{}, err
		}
	}
	return o, nil
}

type PairCardPreview struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
}

func (a *App) PreviewPairCard(raw string) (PairCardPreview, error) {
	var preview PairCardPreview
	if len(raw) == 0 || len(raw) > 1024 {
		return preview, errors.New("Invalid or unsupported pairing card.")
	}
	err := a.request(context.Background(), http.MethodPost, "pair-card/preview", map[string]string{"card": raw}, &preview)
	return preview, err
}

func (a *App) Send(peer, pin string, paths []string, message string) error {
	if peer == "" || ((len(paths) == 0) == (message == "")) {
		return errors.New("choose one device and either files or text")
	}
	kind := "file"
	if message != "" {
		kind = "text"
	}
	return a.enqueue(peer, pin, paths, message, kind)
}

func (a *App) SendClipboard(peer, pin, message string) error {
	if peer == "" || message == "" {
		return errors.New("choose a device and enter clipboard text")
	}
	return a.enqueue(peer, pin, nil, message, "clipboard")
}

func (a *App) enqueue(peer, pin string, paths []string, message, kind string) error {
	if !validBookPin(pin) {
		return errors.New("select a verified device before sending")
	}
	return a.request(context.Background(), http.MethodPost, "send", struct {
		Pin   string   `json:"target_fingerprint"`
		Peer  string   `json:"peer"`
		Paths []string `json:"paths,omitempty"`
		Text  string   `json:"text,omitempty"`
		Kind  string   `json:"kind"`
	}{Pin: pin, Peer: peer, Paths: paths, Text: message, Kind: kind}, nil)
}

func (a *App) Pair(name, address, fingerprint string) error {
	return a.request(context.Background(), http.MethodPost, "peers", map[string]any{"name": name, "address": address, "fingerprint": fingerprint, "require_new": true}, nil)
}
func (a *App) Revoke(name, fingerprint string) error {
	return a.request(context.Background(), http.MethodPost, "revoke", map[string]string{"name": name, "fingerprint": fingerprint}, nil)
}

func (a *App) InboxText(path string) (string, error) {
	const max = 1 << 20
	var list []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	}
	if err := a.request(context.Background(), http.MethodGet, "inbox", nil, &list); err != nil {
		return "", err
	}
	allowed := false
	for _, item := range list {
		if item.Path == path && (item.Kind == "clipboard" || item.Kind == "text" || item.Kind == "url") {
			allowed = true
			break
		}
	}
	rel, err := filepath.Rel("inbox", path)
	if !allowed || err != nil || !filepath.IsLocal(rel) || rel == "." {
		return "", errors.New("not a received text item")
	}
	root, err := os.OpenRoot(filepath.Join(a.state, "inbox"))
	if err != nil {
		return "", err
	}
	defer root.Close()
	st, err := root.Lstat(rel)
	if err != nil || !st.Mode().IsRegular() || st.Size() > max {
		return "", errors.New("received text is unavailable")
	}
	f, err := root.Open(rel)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || len(b) > max {
		return "", errors.New("received text exceeds the clipboard limit")
	}
	return string(b), nil
}

type inboxExport struct {
	Path   string `json:"path"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
	Name   string `json:"name"`
}

func (a *App) exportRecord(path string) (inboxExport, error) {
	var list []inboxExport
	if err := a.request(context.Background(), http.MethodGet, "inbox", nil, &list); err != nil {
		return inboxExport{}, err
	}
	rel, err := filepath.Rel("inbox", filepath.FromSlash(path))
	if err == nil && rel != "." && filepath.IsLocal(rel) && filepath.ToSlash(filepath.Join("inbox", rel)) == filepath.ToSlash(path) {
		for _, item := range list {
			if item.Path == path {
				return item, nil
			}
		}
	}
	return inboxExport{}, errors.New("not a received inbox item")
}

func (a *App) exportInbox(item inboxExport, target string) error {
	if !filepath.IsAbs(target) || item.Size < 0 {
		return errors.New("invalid export location or item size")
	}
	digest, err := hex.DecodeString(item.Digest)
	if err != nil || len(digest) != sha256.Size {
		return errors.New("missing verified inbox digest")
	}
	root, err := os.OpenRoot(a.state)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.FromSlash(item.Path)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() != item.Size {
		return errors.New("received file is unavailable")
	}
	src, err := root.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	actual, err := src.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return errors.New("received file changed")
	}
	dst, err := os.OpenRoot(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer dst.Close()
	stage := ".device-share-" + rand.Text()
	f, err := dst.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dst.Remove(stage)
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(src, item.Size))
	if err != nil {
		return err
	}
	if n != item.Size || !bytes.Equal(h.Sum(nil), digest) {
		return errors.New("received file failed verification")
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = dst.Link(stage, filepath.Base(target)); err != nil {
		return fmt.Errorf("could not publish without replacing existing files: %w", err)
	}
	return nil
}

type ReceivePermissions struct {
	Files     bool `json:"files"`
	Text      bool `json:"text"`
	Clipboard bool `json:"clipboard"`
}

func (a *App) SetPeerPermissions(name, fingerprint string, p ReceivePermissions) error {
	return a.request(context.Background(), http.MethodPost, "peers", map[string]any{"name": name, "fingerprint": fingerprint, "permissions": p, "require_existing": true}, nil)
}

func (a *App) QueueAction(id, action string) error {
	if id == "" {
		return errors.New("missing transfer ID")
	}
	switch action {
	case "cancel", "retry", "prioritize", "discard", "pause", "resume":
	default:
		return errors.New("unsupported queue action")
	}
	return a.request(context.Background(), http.MethodPost, "queue", map[string]string{"id": id, "action": action}, nil)
}

func (a *App) QuickShare() bool        { return a.quick }
func (a *App) OpenInboxOnLaunch() bool { return a.openInbox }

// InitialShareSelection contains paths explicitly handed to this instance by
// the OS launcher. Exposing them to the draft does not inspect file contents,
// start a daemon, select a recipient, or enqueue anything.
func (a *App) InitialShareSelection() []string {
	if a.fileOpens != nil {
		var out []string
		a.fileOpens.flushAndRun(func() {
			a.fileOpenMu.Lock()
			a.initialSelectionRead = true
			out = append([]string{}, a.startupPaths...)
			a.fileOpenMu.Unlock()
		})
		return out
	}
	a.fileOpenMu.Lock()
	a.initialSelectionRead = true
	out := append([]string{}, a.startupPaths...)
	a.fileOpenMu.Unlock()
	return out
}

func parseSecondInstanceSelection(args []string) ([]string, error) {
	fs := flag.NewFlagSet("medrop-second-instance", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	selection := fs.Bool("share-selection", false, "")
	state := fs.String("state", defaultState(), "")
	quick := fs.Bool("quick-share", false, "")
	inbox := fs.Bool("open-inbox", false, "")
	daemon := fs.String("daemon", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if *quick || *inbox || *daemon != "" || !filepath.IsAbs(*state) {
		return nil, errors.New("invalid second desktop launch options")
	}
	return parseShareSelection(*selection, fs.Args())
}

func parseShareSelection(enabled bool, args []string) ([]string, error) {
	if !enabled {
		if len(args) > 0 {
			return nil, errors.New("unexpected paths; use --share-selection -- followed by local paths")
		}
		return nil, nil
	}
	if len(args) < 1 || len(args) > 256 {
		return nil, errors.New("choose between 1 and 256 local files or folders")
	}
	var total int
	paths := make([]string, 0, len(args))
	seen := map[string]bool{}
	for _, raw := range args {
		total += len(raw)
		if len(raw) > 4096 || total > 65536 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 ||
			!filepath.IsAbs(raw) || strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, `\`) {
			return nil, errors.New("choose bounded absolute local paths, not network or device paths")
		}
		path := filepath.Clean(raw)
		if filepath.Dir(path) == path {
			return nil, errors.New("choose a file or folder rather than a volume root")
		}
		if runtime.GOOS == "windows" && strings.Contains(strings.TrimPrefix(path, filepath.VolumeName(path)), ":") {
			return nil, errors.New("choose ordinary files or folders, not alternate streams")
		}
		if seen[path] {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || (!info.Mode().IsRegular() && !info.IsDir()) || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("the selected item is missing or is not a regular file or folder")
		}
		seen[path] = true
		paths = append(paths, path)
	}
	return paths, nil
}

func regularDir(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode()&os.ModeSymlink == 0
}

func regularExecutable(candidate, platform string) string {
	info, err := os.Lstat(candidate)
	if err != nil || !info.Mode().IsRegular() || platform != "windows" && info.Mode().Perm()&0111 == 0 {
		return ""
	}
	return candidate
}

// Discover only the matching companion directory of a complete extracted
// desktop package or a self-contained macOS app bundle. Nothing is executed
// here; launch remains an explicit action.
func bundledDaemonPath(self, platform string) string {
	if !filepath.IsAbs(self) {
		return ""
	}
	path, err := filepath.EvalSymlinks(self)
	if err != nil {
		return ""
	}
	root := filepath.Dir(path)
	if platform == "darwin" {
		if filepath.Base(root) != "MacOS" || filepath.Base(filepath.Dir(root)) != "Contents" || filepath.Base(filepath.Dir(filepath.Dir(root))) != "MeDrop.app" {
			return ""
		}
		contents := filepath.Dir(root)
		helpers := filepath.Join(contents, "Helpers")
		if regularDir(helpers) {
			if candidate := regularExecutable(filepath.Join(helpers, "shared"), platform); candidate != "" {
				return candidate
			}
		}
		root = filepath.Dir(filepath.Dir(contents))
	}
	for _, name := range []string{"DESKTOP-README.md", "SECURITY.md"} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	bin := filepath.Join(root, "bin")
	if !regularDir(bin) {
		return ""
	}
	name := "shared"
	if platform == "windows" {
		name += ".exe"
	}
	return regularExecutable(filepath.Join(bin, name), platform)
}
func (a *App) DaemonExecutable() string {
	if !a.CanStartDaemon() {
		return ""
	}
	return a.daemon
}

func (a *App) CanStartDaemon() bool { return a.state != "" && filepath.IsAbs(a.daemon) }
func (a *App) StartLocalDaemon() error {
	return a.startDaemonAt("127.0.0.1:0", false)
}
func (a *App) startDaemonAt(listen string, exact bool) error {
	a.startMu.Lock()
	defer a.startMu.Unlock()
	if !a.CanStartDaemon() {
		return errors.New("launch the desktop app with an absolute --daemon path to enable this action")
	}
	state, err := filepath.Abs(a.state)
	if err != nil {
		return errors.New("invalid daemon state directory")
	}
	var status json.RawMessage
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	err = a.request(ctx, http.MethodGet, "status", nil, &status)
	cancel()
	if err == nil {
		if exact {
			return errors.New("An engine is already running. Stop it explicitly before changing the listener.")
		}
		return nil
	}
	if exact {
		if _, err := validatedPrivateListen(listen, a.PrivateInterfaces); err != nil {
			return err
		}
	}
	info, err := os.Stat(a.daemon)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("configured daemon executable is unavailable")
	}
	cmd := exec.Command(a.daemon, "--state", state, "--listen", listen)
	if err := cmd.Start(); err != nil {
		return errors.New("could not start the configured daemon")
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	ctx, cancel = context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if a.request(ctx, http.MethodGet, "status", nil, &status) == nil {
				if exact {
					var active struct {
						Address string `json:"address"`
					}
					if json.Unmarshal(status, &active) != nil || active.Address != listen {
						return errors.New("The active engine did not confirm the selected address. Do not assume private sharing is enabled.")
					}
				}
				a.startedEngine.Store(true)
				return nil
			}
		case <-done:
			return errors.New("daemon exited during startup; check your existing service or start it in a terminal")
		case <-ctx.Done():
			return errors.New("daemon startup was not confirmed; use Retry before trying to start it again")
		}
	}
}

// Tailscale candidates are address hints only, never trusted identities.
type TailscaleCandidate struct {
	Name               string   `json:"name"`
	Address            string   `json:"address"`
	AlternateAddresses []string `json:"alternate_addresses,omitempty"`
}
type TailscaleInventory struct {
	Available  bool                 `json:"available"`
	Candidates []TailscaleCandidate `json:"candidates"`
	Message    string               `json:"message"`
}

func (a *App) TailscaleCandidates() (TailscaleInventory, error) {
	view := TailscaleInventory{Candidates: []TailscaleCandidate{}}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.request(ctx, http.MethodGet, "discovery/tailscale", nil, &view)
	if err != nil {
		return TailscaleInventory{}, err
	}
	return view, nil
}

// NearbyCandidates reads only the existing explicitly enabled, scoped LAN discovery.
func (a *App) NearbyCandidates() (TailscaleInventory, error) {
	var view struct {
		Enabled    bool                 `json:"enabled"`
		Candidates []TailscaleCandidate `json:"candidates"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.request(ctx, http.MethodGet, "discovery", nil, &view)
	return TailscaleInventory{Available: view.Enabled, Candidates: view.Candidates}, err
}

type TailscaleGrant struct {
	Peer        string `json:"peer"`
	Fingerprint string `json:"fingerprint"`
	Enabled     bool   `json:"enabled"`
}

func (a *App) TailscaleGrants() ([]TailscaleGrant, error) {
	var view struct {
		Peers []TailscaleGrant `json:"peers"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.request(ctx, http.MethodGet, "discovery/tailscale-grants", nil, &view)
	return view.Peers, err
}

func (a *App) SetTailscaleGrant(peer, pin string, enabled bool) (TailscaleGrant, error) {
	var view TailscaleGrant
	if peer == "" || !validBookPin(pin) {
		return view, errors.New("select a verified peer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.request(ctx, http.MethodPost, "discovery/tailscale-grants", TailscaleGrant{Peer: peer, Fingerprint: pin, Enabled: enabled}, &view)
	return view, err
}

type PrivateInterface struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	VPN     bool   `json:"vpn"`
}

var meshPrefix = netip.MustParsePrefix("100.64.0.0/10")

func privateAddress(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsValid() && addr.Zone() == "" && !addr.IsLoopback() && (addr.IsPrivate() || meshPrefix.Contains(addr))
}

// Select only IPs actually assigned to a live local interface; no wildcard,
// public, link-local, multicast, DNS, or remembered remote address.
func (a *App) PrivateInterfaces() ([]PrivateInterface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("Local interfaces unavailable.")
	}
	out := []PrivateInterface{}
	seen := map[netip.Addr]bool{}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addresses {
			prefix, err := netip.ParsePrefix(raw.String())
			if err != nil {
				continue
			}
			ip := prefix.Addr().Unmap()
			if !privateAddress(ip) || seen[ip] {
				continue
			}
			seen[ip] = true
			out = append(out, PrivateInterface{Name: iface.Name, Address: ip.String(), VPN: meshPrefix.Contains(ip)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].VPN != out[j].VPN {
			return out[i].VPN
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Address < out[j].Address
	})
	return out, nil
}
func validatedPrivateListen(raw string, interfaces func() ([]PrivateInterface, error)) (string, error) {
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", errors.New("Select a private network address and port.")
	}
	addr, err := netip.ParseAddr(host)
	if err != nil || !privateAddress(addr) {
		return "", errors.New("Private sharing requires a specific assigned private address.")
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return "", errors.New("Select a port from 1 to 65535.")
	}
	chosen := addr.Unmap().String()
	choices, err := interfaces()
	if err != nil {
		return "", err
	}
	for _, choice := range choices {
		if choice.Address == chosen {
			return net.JoinHostPort(chosen, strconv.FormatUint(n, 10)), nil
		}
	}
	return "", errors.New("The selected private address is no longer assigned. Refresh network choices.")
}
func (a *App) reviewStartPrivateDaemon(address string, confirm func(string) (bool, error), interfaces func() ([]PrivateInterface, error), launch func(string, bool) error) (bool, error) {
	if !a.CanStartDaemon() {
		return false, errors.New("Configure the trusted daemon executable before starting sharing.")
	}
	bind, err := validatedPrivateListen(address, interfaces)
	if err != nil {
		return false, err
	}
	approved, err := confirm(bind)
	if err != nil || !approved {
		return false, err
	}
	if _, err = validatedPrivateListen(bind, interfaces); err != nil {
		return false, err
	}
	if err = launch(bind, true); err != nil {
		return false, err
	}
	return true, nil
}

type PeerBookView struct {
	Favorites []string            `json:"favorites"`
	Groups    map[string][]string `json:"groups"`
}

func (a *App) PeerBook() (PeerBookView, error) {
	var out PeerBookView
	err := a.request(context.Background(), http.MethodGet, "peer-book", nil, &out)
	return out, err
}

func (a *App) SetFavorite(peer, pin string, enabled bool) error {
	if !validBookPin(pin) || peer == "" {
		return errors.New("select a verified peer")
	}
	action := "unfavorite"
	if enabled {
		action = "favorite"
	}
	return a.request(context.Background(), http.MethodPost, "peer-book", map[string]string{"action": action, "peer": peer, "target_fingerprint": pin}, nil)
}

func validBookPin(pin string) bool {
	decoded, err := hex.DecodeString(pin)
	return err == nil && len(decoded) == 32
}

type ClipboardOfferReceipt struct {
	OfferID string    `json:"offer_id"`
	Expires time.Time `json:"expires"`
}

func validOfferID(id string) bool {
	return len(id) >= 26 && len(id) <= 128 && !strings.ContainsFunc(id, func(ch rune) bool {
		return !(ch >= 'A' && ch <= 'Z' || ch >= '2' && ch <= '7')
	})
}

func (a *App) OfferClipboard(peer, pin, message string) (ClipboardOfferReceipt, error) {
	var out ClipboardOfferReceipt
	if !validBookPin(pin) || peer == "" {
		return out, errors.New("select a verified peer")
	}
	if message == "" || len(message) > 64<<10 {
		return out, errors.New("offer requires text up to 64 KiB")
	}
	if err := a.request(context.Background(), http.MethodPost, "clipboard/offer", map[string]string{"peer": peer, "target_fingerprint": pin, "text": message}, &out); err != nil {
		return out, err
	}
	if !validOfferID(out.OfferID) || out.Expires.IsZero() {
		return ClipboardOfferReceipt{}, errors.New("daemon did not return a clipboard offer receipt")
	}
	return out, nil
}

func (a *App) CancelClipboardOffer(id string) (bool, error) {
	if !validOfferID(id) {
		return false, errors.New("invalid clipboard offer receipt")
	}
	var out struct {
		Cancelled *bool `json:"cancelled"`
	}
	if err := a.request(context.Background(), http.MethodPost, "clipboard/cancel", map[string]string{"offer_id": id}, &out); err != nil {
		return false, err
	}
	if out.Cancelled == nil {
		return false, errors.New("daemon did not return a cancellation result")
	}
	return *out.Cancelled, nil
}

func (a *App) PullClipboard(peer, pin string) (string, error) {
	if !validBookPin(pin) || peer == "" {
		return "", errors.New("select a verified peer")
	}
	var out struct {
		Text string `json:"text"`
	}
	err := a.request(context.Background(), http.MethodPost, "clipboard/pull", map[string]string{"peer": peer, "target_fingerprint": pin}, &out)
	return out.Text, err
}

// --- Sync controls (grants, watches, dry-run/apply) ---

type SyncGrant struct {
	Name        string `json:"name"`
	Peer        string `json:"peer"`
	Root        string `json:"root"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Revision    string `json:"revision,omitempty"`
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

type SyncWatch struct {
	ID          string    `json:"id"`
	Peer        string    `json:"peer"`
	Grant       string    `json:"grant"`
	Source      string    `json:"source"`
	Fingerprint string    `json:"fingerprint"`
	Interval    int       `json:"interval_seconds"`
	Paused      bool      `json:"paused"`
	Next        time.Time `json:"next"`
	LastOK      time.Time `json:"last_ok"`
	LastError   string    `json:"last_error,omitempty"`
	Failures    int       `json:"failures"`
}

var desktopGrantName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,47}$`)

func validGrantName(name string) bool {
	return desktopGrantName.MatchString(name)
}

func validPeerName(name string) bool {
	if name == "" || len(name) > 240 || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// validLocalPath accepts only absolute local paths without control characters.
func validLocalPath(p string, max int) bool {
	if p == "" || len(p) > max || !utf8.ValidString(p) || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
		return false
	}
	for _, r := range p {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func validWatchID(id string) bool {
	if len(id) < 32 || len(id) > 128 {
		return false
	}
	raw, err := hex.DecodeString(id)
	return err == nil && len(raw) >= 16 && len(raw) <= 64
}

func (a *App) SyncGrants() ([]SyncGrant, error) {
	grants := []SyncGrant{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.request(ctx, http.MethodGet, "sync/grants", nil, &grants); err != nil {
		return nil, err
	}
	if grants == nil {
		grants = []SyncGrant{}
	}
	return grants, nil
}

func (a *App) AddSyncGrant(name, peer, root string) (SyncGrant, error) {
	var out SyncGrant
	if !validGrantName(name) {
		return out, errors.New("grant name must start with a letter or digit and use up to 48 letters, digits, dots, dashes or underscores")
	}
	if !validPeerName(peer) {
		return out, errors.New("choose a paired device for the grant")
	}
	if !validLocalPath(root, 4096) {
		return out, errors.New("choose an absolute local folder for the grant destination")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	err := a.request(ctx, http.MethodPost, "sync/grants", map[string]string{"name": name, "peer": peer, "root": root}, &out)
	return out, err
}

func (a *App) RevokeSyncGrant(name string) error {
	if !validGrantName(name) {
		return errors.New("invalid grant name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.request(ctx, http.MethodDelete, "sync/grants/"+url.PathEscape(name), nil, nil)
}

func (a *App) SyncWatches() ([]SyncWatch, error) {
	watches := []SyncWatch{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.request(ctx, http.MethodGet, "sync/watches", nil, &watches); err != nil {
		return nil, err
	}
	if watches == nil {
		watches = []SyncWatch{}
	}
	return watches, nil
}

func (a *App) AddSyncWatch(peer, grant, source string, intervalSeconds int) (SyncWatch, error) {
	var out SyncWatch
	if !validPeerName(peer) {
		return out, errors.New("choose a paired device for the watch")
	}
	if !validGrantName(grant) {
		return out, errors.New("choose a valid grant name for the watch")
	}
	if !validLocalPath(source, 4096) {
		return out, errors.New("choose an absolute local source folder for the watch")
	}
	if intervalSeconds < 60 || intervalSeconds > 86400 {
		return out, errors.New("watch interval must be between 60 and 86400 seconds")
	}
	payload := map[string]any{
		"action":           "add",
		"peer":             peer,
		"grant":            grant,
		"source":           source,
		"interval_seconds": intervalSeconds,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := a.request(ctx, http.MethodPost, "sync/watches", payload, &out); err != nil {
		return out, err
	}
	if out.ID == "" && out.Grant == "" {
		return out, errors.New("daemon did not return the created watch")
	}
	return out, nil
}

func (a *App) SyncWatchAction(id, action string) (SyncWatch, error) {
	var out SyncWatch
	if !validWatchID(id) {
		return out, errors.New("invalid watch ID")
	}
	switch action {
	case "pause", "resume", "remove":
	default:
		return out, errors.New("unsupported watch action")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := a.request(ctx, http.MethodPost, "sync/watches", map[string]string{"action": action, "id": id}, &out)
	return out, err
}

func (a *App) RunSync(peer, grant, source string, dryRun bool) (SyncResult, error) {
	out := SyncResult{Files: []SyncFile{}}
	if !validPeerName(peer) {
		return out, errors.New("choose a paired device")
	}
	if !validGrantName(grant) {
		return out, errors.New("choose a valid grant")
	}
	if !validLocalPath(source, 4096) {
		return out, errors.New("choose an absolute local source folder")
	}
	payload := struct {
		Peer   string `json:"peer"`
		Grant  string `json:"grant"`
		Source string `json:"source"`
		DryRun bool   `json:"dry_run"`
	}{Peer: peer, Grant: grant, Source: source, DryRun: dryRun}
	timeout := 45 * time.Minute
	if dryRun {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := a.call(ctx, http.MethodPost, "sync", payload, &out, requestOptions{timeout: timeout, accept: map[int]bool{http.StatusConflict: true}})
	if out.Files == nil {
		out.Files = []SyncFile{}
	}
	if err != nil {
		return out, err
	}
	if out.Error != "" {
		return out, errors.New(out.Error)
	}
	return out, nil
}

// --- Receiving settings (conflict policy, receiving directories) ---

type ReceivingConfig struct {
	ConflictPolicy      string `json:"conflict_policy"`
	DefaultDir          string `json:"default_dir"`
	PreserveTimes       bool   `json:"preserve_times"`
	PreservePermissions bool   `json:"preserve_permissions"`
	RequireApproval     *bool  `json:"require_approval,omitempty"`
}

type PeerReceivingConfig struct {
	ReceivingDir string `json:"receiving_dir"`
}

type ReceivingSettings struct {
	Receiving ReceivingConfig                `json:"receiving"`
	PerPeer   map[string]PeerReceivingConfig `json:"per_peer"`
}

var conflictPolicies = map[string]bool{
	"reject":  true,
	"rename":  true,
	"skip":    true,
	"replace": true,
	"compare": true,
}

func configUnavailable(err error) error {
	var he *daemonHTTPError
	if errors.As(err, &he) && he.Status == http.StatusNotFound {
		return errors.New("the installed daemon does not provide receiving settings (GET/POST /v1/config is unavailable); update the daemon to use this panel")
	}
	return err
}

func (a *App) GetConfig() (ReceivingSettings, error) {
	var out ReceivingSettings
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.request(ctx, http.MethodGet, "config", nil, &out); err != nil {
		return out, configUnavailable(err)
	}
	if out.PerPeer == nil {
		out.PerPeer = map[string]PeerReceivingConfig{}
	}
	return out, nil
}

func decodeStringValue(raw json.RawMessage) (string, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil {
		return "", false
	}
	return s, true
}

func decodeBoolValue(raw json.RawMessage) (bool, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(t, &b); err != nil {
		return false, false
	}
	return b, true
}

func decodeObjectValue(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(t, "{") {
		return nil, errors.New("not a JSON object")
	}
	var obj map[string]json.RawMessage
	dec := json.NewDecoder(strings.NewReader(t))
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, errors.New("not a JSON object")
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("extra data after JSON object")
	}
	return obj, nil
}

func validateReceivingPatch(raw json.RawMessage) (int, error) {
	obj, err := decodeObjectValue(raw)
	if err != nil {
		return 0, errors.New("receiving settings must be a JSON object")
	}
	if len(obj) == 0 {
		return 0, errors.New("receiving settings are empty")
	}
	for key, val := range obj {
		switch key {
		case "conflict_policy":
			s, ok := decodeStringValue(val)
			if !ok || !conflictPolicies[s] {
				return 0, errors.New("conflict_policy must be one of reject, rename, skip, replace or compare")
			}
		case "default_dir":
			s, ok := decodeStringValue(val)
			if !ok {
				return 0, errors.New("default_dir must be a folder path string")
			}
			if s != "" && !validLocalPath(s, 4096) {
				return 0, errors.New("default_dir must be an absolute folder path without control characters, or empty")
			}
		case "preserve_times", "preserve_permissions", "require_approval":
			if _, ok := decodeBoolValue(val); !ok {
				return 0, fmt.Errorf("%s must be true or false", key)
			}
		default:
			return 0, fmt.Errorf("unknown receiving setting %q", key)
		}
	}
	return len(obj), nil
}

func validatePerPeerPatch(raw json.RawMessage) (int, error) {
	obj, err := decodeObjectValue(raw)
	if err != nil {
		return 0, errors.New("per_peer settings must be a JSON object")
	}
	if len(obj) == 0 {
		return 0, errors.New("per_peer settings are empty")
	}
	for name, val := range obj {
		if !validPeerName(name) {
			return 0, errors.New("per_peer device names must be non-empty without control characters")
		}
		entry, err := decodeObjectValue(val)
		if err != nil {
			return 0, errors.New("per_peer device settings must be a JSON object")
		}
		if len(entry) == 0 {
			return 0, errors.New("per_peer device settings are empty")
		}
		for key, v := range entry {
			if key != "receiving_dir" {
				return 0, fmt.Errorf("unknown per_peer setting %q", key)
			}
			s, ok := decodeStringValue(v)
			if !ok {
				return 0, errors.New("receiving_dir must be a folder path string")
			}
			if s != "" && !validLocalPath(s, 4096) {
				return 0, errors.New("receiving_dir must be an absolute folder path without control characters, or empty")
			}
		}
	}
	return len(obj), nil
}

// UpdateConfig accepts a JSON object containing only "receiving" and/or "per_peer" fields.
func (a *App) UpdateConfig(partialJson string) error {
	if len(partialJson) == 0 || len(partialJson) > 64<<10 || !utf8.ValidString(partialJson) {
		return errors.New("settings update must be valid UTF-8 JSON under 64 KiB")
	}
	trimmed := strings.TrimSpace(partialJson)
	if !strings.HasPrefix(trimmed, "{") {
		return errors.New("settings update must be a JSON object")
	}
	top, err := decodeObjectValue(json.RawMessage(trimmed))
	if err != nil {
		return errors.New("settings update must be a JSON object with valid values")
	}
	fields := 0
	for key, raw := range top {
		switch key {
		case "receiving":
			n, err := validateReceivingPatch(raw)
			if err != nil {
				return err
			}
			fields += n
		case "per_peer":
			n, err := validatePerPeerPatch(raw)
			if err != nil {
				return err
			}
			fields += n
		default:
			return fmt.Errorf("unknown setting %q", key)
		}
	}
	if fields == 0 {
		return errors.New("no settings to update")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	payload := json.RawMessage(trimmed)
	if err := a.call(ctx, http.MethodPost, "config", payload, nil, requestOptions{}); err != nil {
		return configUnavailable(err)
	}
	return nil
}

// --- Diagnostics ---

// Releases set this with -ldflags "-X main.desktopVersion=<version>".
var desktopVersion = "0.1.0-dev"

var desktopLookPath = exec.LookPath
var desktopGOOS = runtime.GOOS
var desktopGOARCH = runtime.GOARCH
var doctorTools = []string{"scp", "rsync", "wl-paste", "xclip", "pbpaste", "powershell.exe"}

type DaemonStatus struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	Fingerprint string `json:"fingerprint"`
	Version     string `json:"version,omitempty"`
}

type DiagnosticPeer struct {
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	Endpoints   []string `json:"endpoints,omitempty"`
	Fingerprint string   `json:"fingerprint"`
}

type Diagnostics struct {
	AppVersion      string           `json:"app_version"`
	DaemonReachable bool             `json:"daemon_reachable"`
	DaemonError     string           `json:"daemon_error,omitempty"`
	DaemonVersion   string           `json:"daemon_version,omitempty"`
	StateDir        string           `json:"state_dir"`
	OS              string           `json:"os"`
	Arch            string           `json:"arch"`
	Status          DaemonStatus     `json:"status"`
	Peers           []DiagnosticPeer `json:"peers"`
	OptionalTools   map[string]bool  `json:"optional_tools"`
}

func (a *App) Diagnostics() (Diagnostics, error) {
	diag := Diagnostics{
		AppVersion:    desktopVersion,
		StateDir:      a.state,
		OS:            desktopGOOS,
		Arch:          desktopGOARCH,
		Peers:         []DiagnosticPeer{},
		OptionalTools: map[string]bool{},
	}
	for _, tool := range doctorTools {
		_, err := desktopLookPath(tool)
		diag.OptionalTools[tool] = err == nil
	}
	if a.state == "" {
		diag.DaemonError = "select the daemon state directory"
		return diag, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.request(ctx, http.MethodGet, "status", nil, &diag.Status); err != nil {
		diag.DaemonError = err.Error()
		return diag, nil
	}
	diag.DaemonReachable = true
	diag.DaemonVersion = diag.Status.Version
	var peers []DiagnosticPeer
	if err := a.request(ctx, http.MethodGet, "peers", nil, &peers); err != nil {
		diag.DaemonError = "Peer routes unavailable: " + err.Error()
		return diag, nil
	}
	for _, p := range peers {
		if p.Endpoints == nil {
			p.Endpoints = []string{}
		}
		diag.Peers = append(diag.Peers, p)
	}
	return diag, nil
}

// --- Native integration: notifications ---

type commandPlan struct {
	Name string
	Args []string
	Env  []string
}

var notifyRunner = func(plan commandPlan) error {
	cmd := exec.Command(plan.Name, plan.Args...)
	if len(plan.Env) > 0 {
		cmd.Env = append(os.Environ(), plan.Env...)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func cleanNotificationText(s string, maxRunes int) (string, bool) {
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", false
	}
	var b strings.Builder
	count := 0
	truncated := false
	space := false
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			r = ' '
		}
		// Windows puts this in XML and Linux reads it as markup.
		switch r {
		case '<':
			r = '‹'
		case '>':
			r = '›'
		}
		if r == ' ' {
			if b.Len() == 0 || space {
				continue
			}
			space = true
			b.WriteByte(' ')
			continue
		}
		space = false
		if count >= maxRunes {
			truncated = true
			break
		}
		b.WriteRune(r)
		count++
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "", false
	}
	if truncated {
		rs := []rune(out)
		if len(rs) > 1 {
			out = string(rs[:len(rs)-1]) + "…"
		}
	}
	return out, true
}

func notificationPlan(goos, title, body string) (commandPlan, error) {
	cleanTitle, ok := cleanNotificationText(title, 100)
	if !ok {
		return commandPlan{}, errors.New("notification title must be non-empty UTF-8 text")
	}
	cleanBody, ok := cleanNotificationText(body, 320)
	if !ok {
		return commandPlan{}, errors.New("notification body must be non-empty UTF-8 text")
	}
	switch goos {
	case "darwin":
		// Text is passed as osascript run arguments, never interpolated into AppleScript source.
		return commandPlan{
			Name: "osascript",
			Args: []string{
				"-e", "on run argv",
				"-e", `display notification (item 2 of argv) with title (item 1 of argv)`,
				"-e", "end run",
				cleanTitle, cleanBody,
			},
		}, nil
	case "linux":
		return commandPlan{Name: "notify-send", Args: []string{"--app-name=MeDrop", "--", cleanTitle, cleanBody}}, nil
	case "windows":
		const script = `Add-Type -AssemblyName System.Windows.Forms; Add-Type -AssemblyName System.Drawing; $n = New-Object System.Windows.Forms.NotifyIcon; $n.Icon = [System.Drawing.SystemIcons]::Information; $n.BalloonTipTitle = $env:DEVICE_SHARE_NOTIFY_TITLE; $n.BalloonTipText = $env:DEVICE_SHARE_NOTIFY_BODY; $n.Visible = $true; $n.ShowBalloonTip(5000); Start-Sleep -Seconds 6; $n.Dispose()`
		return commandPlan{
			Name: "powershell.exe",
			Args: []string{"-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script},
			Env:  []string{"DEVICE_SHARE_NOTIFY_TITLE=" + cleanTitle, "DEVICE_SHARE_NOTIFY_BODY=" + cleanBody},
		}, nil
	default:
		return commandPlan{}, errors.New("desktop notifications are not supported on this platform")
	}
}

// Notify starts the platform notifier for an opt-in, already sanitized notification.
func (a *App) Notify(title, body string) error {
	plan, err := notificationPlan(desktopGOOS, title, body)
	if err != nil {
		return err
	}
	cleanTitle, _ := cleanNotificationText(title, 100)
	cleanBody, _ := cleanNotificationText(body, 320)
	a.notificationMu.Lock()
	ready, denied := a.notificationsReady, a.notificationsDenied
	a.notificationMu.Unlock()
	if denied {
		return nil // the person said no to the system prompt
	}
	if ready && a.ctx != nil {
		if err := wailsruntime.SendNotification(a.ctx, wailsruntime.NotificationOptions{ID: makeNotificationID(), Title: cleanTitle, Body: cleanBody}); err == nil {
			return nil
		}
	}
	if err := notifyRunner(plan); err != nil {
		return errors.New("could not start the desktop notifier for this platform")
	}
	return nil
}

func (a *App) SetWindowHidden(hidden bool) bool {
	if a.background != nil && a.ctx != nil {
		a.background.setHidden(hidden)
		if !hidden {
			return a.background.consumeResume()
		}
	}
	return false
}

// closeWindow and windowShown bracket the time a closed window is kept running.
func (a *App) closeWindow() {
	a.background.closed.Store(true)
	a.background.setHidden(true)
}

func (a *App) windowShown() {
	revealWindow()
	a.background.closed.Store(false)
	a.background.setHidden(false)
}

func (a *App) WindowIsHidden() bool { return a.background != nil && a.background.hidden.Load() }

func (a *App) RememberRequestNotification(id string) {
	if a.background == nil || len(id) == 0 || len(id) > 256 {
		return
	}
	a.background.remember(id)
}

func (a *App) SetRequestNotifications(enabled bool) {
	a.notificationsEnabled.Store(enabled)
}

func (a *App) sendRequestNotification(id, title, body string) {
	if !a.notificationsEnabled.Load() {
		return
	}
	cleanTitle, okTitle := cleanNotificationText(title, 100)
	cleanBody, okBody := cleanNotificationText(body, 320)
	if !okTitle || !okBody {
		return
	}
	a.notificationMu.Lock()
	ready := a.notificationsReady
	a.notificationMu.Unlock()
	if ready && a.ctx != nil {
		if err := wailsruntime.SendNotification(a.ctx, wailsruntime.NotificationOptions{ID: id, Title: cleanTitle, Body: cleanBody, Data: map[string]interface{}{"request_id": id}}); err == nil {
			return
		}
	}
	_ = a.Notify(cleanTitle, cleanBody)
}

func makeNotificationID() string {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	return hex.EncodeToString(id[:])
}

func (a *App) notificationsAsked() bool {
	a.notificationMu.Lock()
	defer a.notificationMu.Unlock()
	return a.notificationPermissionAsked
}

// prepareNotifications asks once, and only after Receiving is on.
func (a *App) prepareNotifications() {
	if a.ctx == nil {
		return
	}
	a.notificationMu.Lock()
	if a.notificationsReady || a.notificationPermissionAsked {
		a.notificationMu.Unlock()
		return
	}
	a.notificationPermissionAsked = true
	a.notificationMu.Unlock()
	if !wailsruntime.IsNotificationAvailable(a.ctx) || wailsruntime.InitializeNotifications(a.ctx) != nil {
		return
	}
	allowed, err := wailsruntime.CheckNotificationAuthorization(a.ctx)
	if err != nil {
		return
	}
	if !allowed {
		allowed, err = wailsruntime.RequestNotificationAuthorization(a.ctx)
	}
	if err != nil {
		return
	}
	if !allowed {
		a.notificationMu.Lock()
		a.notificationsDenied = true
		a.notificationMu.Unlock()
		return
	}
	a.notificationMu.Lock()
	a.notificationsReady = true
	a.notificationMu.Unlock()
	wailsruntime.OnNotificationResponse(a.ctx, func(result wailsruntime.NotificationResult) {
		if result.Error != nil || result.Response.ID == "" {
			return
		}
		a.windowShown()
		wailsruntime.WindowUnminimise(a.ctx)
		wailsruntime.Show(a.ctx)
	})
}

// --- Native integration: reveal a received inbox item ---

func revealPlan(goos, path string) (commandPlan, error) {
	if !filepath.IsAbs(path) || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return commandPlan{}, errors.New("invalid inbox file path")
	}
	for _, r := range path {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return commandPlan{}, errors.New("invalid inbox file path")
		}
	}
	switch goos {
	case "darwin":
		return commandPlan{Name: "open", Args: []string{"-R", path}}, nil
	case "windows":
		if strings.ContainsAny(path, "\"") {
			return commandPlan{}, errors.New("invalid inbox file path")
		}
		return commandPlan{Name: "explorer.exe", Args: []string{"/select,", path}}, nil
	case "linux":
		return commandPlan{Name: "xdg-open", Args: []string{filepath.Dir(path)}}, nil
	default:
		return commandPlan{}, errors.New("opening the file manager is not supported on this platform")
	}
}

var revealRunner = func(plan commandPlan) error {
	return exec.Command(plan.Name, plan.Args...).Run()
}

// RevealInbox opens the file manager for a file listed by the daemon inbox,
// after confirming it resolves inside the local inbox tree.
func (a *App) RevealInbox(path string) error {
	item, err := a.exportRecord(path)
	if err != nil {
		return err
	}
	if a.state == "" {
		return errors.New("select the daemon state directory")
	}
	stateAbs, err := filepath.Abs(a.state)
	if err != nil {
		return errors.New("select the daemon state directory")
	}
	inboxAbs := filepath.Join(stateAbs, "inbox")
	rel, err := filepath.Rel("inbox", filepath.FromSlash(item.Path))
	if err != nil || rel == "." || !filepath.IsLocal(rel) || filepath.ToSlash(filepath.Join("inbox", rel)) != filepath.ToSlash(item.Path) {
		return errors.New("not a received inbox item")
	}
	root, err := os.OpenRoot(stateAbs)
	if err != nil {
		return errors.New("received file is unavailable")
	}
	defer root.Close()
	info, err := root.Lstat(filepath.Join("inbox", rel))
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("received file is unavailable")
	}
	realInbox, err := filepath.EvalSymlinks(inboxAbs)
	if err != nil {
		return errors.New("received file is unavailable")
	}
	realFile, err := filepath.EvalSymlinks(filepath.Join(inboxAbs, rel))
	if err != nil {
		return errors.New("received file is unavailable")
	}
	realRel, err := filepath.Rel(realInbox, realFile)
	if err != nil || realRel == "." || !filepath.IsLocal(realRel) {
		return errors.New("received file is outside the inbox")
	}
	plan, err := revealPlan(desktopGOOS, filepath.Join(inboxAbs, rel))
	if err != nil {
		return err
	}
	if err := revealRunner(plan); err != nil {
		return errors.New("could not open the file manager")
	}
	return nil
}

// --- Native integration: opt-in per-user autostart entries ---

const autostartMarker = "Device Share desktop opt-in autostart"
const autostartLabel = "dev.deviceshare.desktop"
const legacyAutostartLabel = "deviceshare.desktop"
const desktopBundleID = "dev.deviceshare.desktop"
const autostartInstallPS = `$ErrorActionPreference = 'Stop'
$link = $env:DEVICE_SHARE_AUTOSTART_LINK
$target = $env:DEVICE_SHARE_AUTOSTART_TARGET
$arguments = $env:DEVICE_SHARE_AUTOSTART_ARGS
$shell = New-Object -ComObject WScript.Shell
$shortcut = $shell.CreateShortcut($link)
$shortcut.TargetPath = $target
$shortcut.Arguments = $arguments
$shortcut.WorkingDirectory = (Split-Path -Parent $target)
$shortcut.Save()`
const autostartRemovePS = `$ErrorActionPreference = 'Stop'
$link = $env:DEVICE_SHARE_AUTOSTART_LINK
if (Test-Path -LiteralPath $link) {
  $shell = New-Object -ComObject WScript.Shell
  $existing = $shell.CreateShortcut($link)
  $leaf = Split-Path -Leaf $existing.TargetPath
  if ($existing.TargetPath -ine $env:DEVICE_SHARE_AUTOSTART_TARGET -and $leaf -ine 'device-share-desktop.exe') { throw 'existing startup shortcut was not created by this app' }
  Remove-Item -LiteralPath $link -Force
}`
const autostartMigrateCheckPS = `$ErrorActionPreference = 'Stop'
$link = $env:DEVICE_SHARE_AUTOSTART_LINK
if (-not (Test-Path -LiteralPath $link)) { exit 1 }
$shell = New-Object -ComObject WScript.Shell
$existing = $shell.CreateShortcut($link)
$leaf = Split-Path -Leaf $existing.TargetPath
if ($existing.TargetPath -ine $env:DEVICE_SHARE_AUTOSTART_TARGET -and $leaf -ine 'device-share-desktop.exe') { exit 1 }
exit 0`

var autostartRunner = func(plan commandPlan) error {
	cmd := exec.Command(plan.Name, plan.Args...)
	if len(plan.Env) > 0 {
		cmd.Env = append(os.Environ(), plan.Env...)
	}
	return cmd.Run()
}

type AutostartStatus struct {
	Supported bool   `json:"supported"`
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Platform  string `json:"platform"`
	Message   string `json:"message"`
}

func (a *App) homeDir() (string, error) {
	if a.home != "" {
		return a.home, nil
	}
	return os.UserHomeDir()
}

func autostartPath(goos, home string) (string, error) {
	if home == "" || !filepath.IsAbs(home) || !utf8.ValidString(home) || strings.ContainsRune(home, 0) {
		return "", errors.New("cannot determine the user home directory for autostart")
	}
	for _, r := range home {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "", errors.New("cannot determine the user home directory for autostart")
		}
	}
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", autostartLabel+".plist"), nil
	case "linux":
		return filepath.Join(home, ".config", "autostart", "medrop.desktop"), nil
	case "windows":
		return filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "MeDrop.lnk"), nil
	default:
		return "", errors.New("login autostart is not supported on this platform")
	}
}

func legacyAutostartPath(goos, home string) (string, error) {
	if _, err := autostartPath(goos, home); err != nil {
		return "", err
	}
	switch goos {
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", legacyAutostartLabel+".plist"), nil
	case "linux":
		return filepath.Join(home, ".config", "autostart", "device-share-desktop.desktop"), nil
	case "windows":
		return filepath.Join(home, "AppData", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Startup", "Device Share.lnk"), nil
	default:
		return "", errors.New("login autostart is not supported on this platform")
	}
}

// appRestartExecutableFrom picks the path to relaunch this app. Inside a
// Linux AppImage mount, $APPIMAGE is preferred only when it is an absolute
// path to a regular file and APPDIR is an ancestor of the running binary.
func appRestartExecutableFrom(goos, exe, appImage, appDir string) string {
	if goos == "linux" && appImage != "" && appDir != "" &&
		filepath.IsAbs(appImage) && filepath.IsAbs(appDir) && filepath.IsAbs(exe) {
		cleanExe := filepath.Clean(exe)
		cleanAppDir := filepath.Clean(appDir)
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			cleanExe = resolved
		}
		if resolved, err := filepath.EvalSymlinks(appDir); err == nil {
			cleanAppDir = resolved
		}
		if rel, err := filepath.Rel(cleanAppDir, cleanExe); err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if info, err := os.Lstat(appImage); err == nil && info.Mode().IsRegular() {
				return filepath.Clean(appImage)
			}
		}
	}
	return exe
}

func appRestartExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if abs, absErr := filepath.Abs(exe); absErr == nil {
		exe = abs
	}
	return appRestartExecutableFrom(desktopGOOS, exe, os.Getenv("APPIMAGE"), os.Getenv("APPDIR")), nil
}

func validAutostartTarget(exe string, args []string) error {
	if !filepath.IsAbs(exe) || !utf8.ValidString(exe) || strings.ContainsRune(exe, 0) {
		return errors.New("desktop executable path must be absolute")
	}
	for _, r := range exe {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return errors.New("desktop executable path contains control characters")
		}
	}
	for _, arg := range args {
		if !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) || strings.ContainsAny(arg, "\r\n") {
			return errors.New("autostart argument contains invalid characters")
		}
		for _, r := range arg {
			if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
				return errors.New("autostart argument contains control characters")
			}
		}
	}
	return nil
}

func renderLaunchAgent(exe string, args []string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	b.WriteString("<!-- " + autostartMarker + " -->\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	b.WriteString("  <key>Label</key><string>" + autostartLabel + "</string>\n")
	b.WriteString("  <key>AssociatedBundleIdentifiers</key>\n  <array>\n    <string>" + desktopBundleID + "</string>\n  </array>\n")
	b.WriteString("  <key>ProgramArguments</key>\n  <array>\n")
	for _, arg := range append([]string{exe}, args...) {
		b.WriteString("    <string>")
		if err := xml.EscapeText(&b, []byte(arg)); err != nil {
			return nil, err
		}
		b.WriteString("</string>\n")
	}
	b.WriteString("  </array>\n  <key>RunAtLoad</key><true/>\n  <key>ProcessType</key><string>Interactive</string>\n</dict>\n</plist>\n")
	return b.Bytes(), nil
}

func desktopExecArg(arg string) string {
	arg = strings.ReplaceAll(arg, "%", "%%")
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range arg {
		switch r {
		case '\\', '"', '`', '$':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func renderDesktopEntry(exe string, args []string) []byte {
	all := append([]string{exe}, args...)
	parts := make([]string, len(all))
	for i, arg := range all {
		parts[i] = desktopExecArg(arg)
	}
	return []byte("[Desktop Entry]\nType=Application\nName=MeDrop\nComment=" + autostartMarker + "\nExec=" + strings.Join(parts, " ") + "\nTerminal=false\nX-GNOME-Autostart-enabled=true\n")
}

func windowsQuoteArg(arg string) string {
	if arg == "" {
		return `""`
	}
	if !strings.ContainsAny(arg, " \t\"") {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for _, r := range arg {
		switch r {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat("\\", slashes*2+1))
			b.WriteRune('"')
			slashes = 0
		default:
			if slashes > 0 {
				b.WriteString(strings.Repeat("\\", slashes))
				slashes = 0
			}
			b.WriteRune(r)
		}
	}
	if slashes > 0 {
		b.WriteString(strings.Repeat("\\", slashes*2))
	}
	b.WriteByte('"')
	return b.String()
}

func writeAutostartFile(dir, path string, content []byte) error {
	f, err := os.CreateTemp(dir, ".device-share-autostart-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (a *App) autostartLocation() (goos, home, path string, err error) {
	home, err = a.homeDir()
	if err != nil {
		return "", "", "", errors.New("cannot determine the user home directory")
	}
	goos = desktopGOOS
	path, err = autostartPath(goos, home)
	return goos, home, path, err
}

func (a *App) autostartTarget() (string, []string, error) {
	exe, err := appRestartExecutable()
	if err != nil {
		return "", nil, errors.New("cannot determine the desktop executable path")
	}
	var args []string
	if a.state != "" {
		state, err := filepath.Abs(a.state)
		if err != nil || !validLocalPath(state, 4096) {
			return "", nil, errors.New("invalid daemon state directory for autostart")
		}
		args = []string{"--state", state}
	}
	if desktopGOOS == "darwin" {
		args = append(args, "--background")
	}
	if err := validAutostartTarget(exe, args); err != nil {
		return "", nil, err
	}
	return exe, args, nil
}

func autostartOwnedFile(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	raw, readErr := os.ReadFile(path)
	return readErr == nil && bytes.Contains(raw, []byte(autostartMarker))
}

func (a *App) removeLegacyAutostart(goos, home, exe string) {
	legacy, err := legacyAutostartPath(goos, home)
	if err != nil || legacy == "" {
		return
	}
	info, err := os.Lstat(legacy)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if goos == "windows" {
		_ = autostartRunner(commandPlan{
			Name: "powershell.exe",
			Args: []string{"-NoProfile", "-NonInteractive", "-Command", autostartRemovePS},
			Env: []string{
				"DEVICE_SHARE_AUTOSTART_LINK=" + legacy,
				"DEVICE_SHARE_AUTOSTART_TARGET=" + exe,
			},
		})
		return
	}
	if autostartOwnedFile(legacy) {
		_ = os.Remove(legacy)
	}
}

// migrateLegacyAutostart replaces an older version's login item with the
// current entry so upgrading never leaves duplicates. It does nothing when no
// older entry owned by this app exists.
func (a *App) migrateLegacyAutostart() {
	goos, home, path, err := a.autostartLocation()
	if err != nil {
		return
	}
	legacy, err := legacyAutostartPath(goos, home)
	if err != nil {
		return
	}
	info, statErr := os.Lstat(legacy)
	if statErr != nil || !info.Mode().IsRegular() {
		return
	}
	exe, _, err := a.autostartTarget()
	if err != nil {
		return
	}
	if goos == "windows" {
		check := commandPlan{
			Name: "powershell.exe",
			Args: []string{"-NoProfile", "-NonInteractive", "-Command", autostartMigrateCheckPS},
			Env: []string{
				"DEVICE_SHARE_AUTOSTART_LINK=" + legacy,
				"DEVICE_SHARE_AUTOSTART_TARGET=" + exe,
			},
		}
		if err := autostartRunner(check); err != nil {
			return
		}
	} else if !autostartOwnedFile(legacy) {
		return
	}
	if newInfo, err := os.Lstat(path); err == nil {
		if !newInfo.Mode().IsRegular() {
			return
		}
		if goos == "windows" || autostartOwnedFile(path) {
			a.removeLegacyAutostart(goos, home, exe)
		}
		return
	} else if !os.IsNotExist(err) {
		return
	}
	_ = a.InstallAutostart()
}

// refreshAutostart adds the menu bar start to a macOS login entry from before
// there was one. Only an entry this very copy wrote is touched, so running
// another copy never repoints the login item.
func (a *App) refreshAutostart() {
	goos, _, path, err := a.autostartLocation()
	if err != nil || goos != "darwin" {
		return
	}
	exe, args, err := a.autostartTarget()
	if err != nil {
		return
	}
	old, err := renderLaunchAgent(exe, slices.DeleteFunc(args, func(s string) bool { return s == "--background" }))
	if err != nil {
		return
	}
	if raw, err := os.ReadFile(path); err == nil && bytes.Equal(raw, old) {
		_ = a.InstallAutostart()
	}
}

// GetAutostart reports whether a per-user login launch entry is present. It never writes anything.
func (a *App) GetAutostart() (AutostartStatus, error) {
	goos, _, path, err := a.autostartLocation()
	out := AutostartStatus{Platform: goos}
	if err != nil {
		out.Message = err.Error()
		return out, nil
	}
	out.Supported = true
	out.Path = path
	info, statErr := os.Lstat(path)
	if os.IsNotExist(statErr) {
		out.Message = "No login launch entry is installed."
		return out, nil
	}
	if statErr != nil || !info.Mode().IsRegular() {
		out.Message = "A file not created by this app exists at this path."
		return out, nil
	}
	if goos == "windows" {
		out.Installed = true
		out.Message = "A login shortcut exists at this path."
		return out, nil
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Contains(raw, []byte(autostartMarker)) {
		out.Message = "A file not created by this app exists at this path."
		return out, nil
	}
	out.Installed = true
	out.Message = "Login launch entry is installed."
	return out, nil
}

// InstallAutostart writes a per-user login entry only when explicitly invoked by the user.
func (a *App) InstallAutostart() error {
	goos, home, path, err := a.autostartLocation()
	if err != nil {
		return err
	}
	exe, args, err := a.autostartTarget()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if goos == "windows" {
		quoted := make([]string, len(args))
		for i, arg := range args {
			quoted[i] = windowsQuoteArg(arg)
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return errors.New("could not prepare the startup folder")
		}
		plan := commandPlan{
			Name: "powershell.exe",
			Args: []string{"-NoProfile", "-NonInteractive", "-Command", autostartInstallPS},
			Env: []string{
				"DEVICE_SHARE_AUTOSTART_LINK=" + path,
				"DEVICE_SHARE_AUTOSTART_TARGET=" + exe,
				"DEVICE_SHARE_AUTOSTART_ARGS=" + strings.Join(quoted, " "),
			},
		}
		if err := autostartRunner(plan); err != nil {
			return errors.New("could not create the startup shortcut")
		}
		a.removeLegacyAutostart(goos, home, exe)
		return nil
	}
	var content []byte
	switch goos {
	case "darwin":
		content, err = renderLaunchAgent(exe, args)
	case "linux":
		content = renderDesktopEntry(exe, args)
	default:
		return errors.New("login autostart is not supported on this platform")
	}
	if err != nil {
		return errors.New("could not render the autostart entry")
	}
	if info, statErr := os.Lstat(path); statErr == nil {
		if !info.Mode().IsRegular() {
			return errors.New("refusing to replace a non-regular autostart entry")
		}
		existing, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Contains(existing, []byte(autostartMarker)) {
			return errors.New("refusing to replace an existing autostart entry not created by this app")
		}
	} else if !os.IsNotExist(statErr) {
		return errors.New("could not inspect the autostart folder")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return errors.New("could not prepare the autostart folder")
	}
	if err := writeAutostartFile(dir, path, content); err != nil {
		return errors.New("could not write the autostart entry")
	}
	a.removeLegacyAutostart(goos, home, exe)
	return nil
}

// RemoveAutostart deletes only a login entry carrying this app's marker.
func (a *App) RemoveAutostart() error {
	goos, home, path, err := a.autostartLocation()
	if err != nil {
		return err
	}
	info, statErr := os.Lstat(path)
	if os.IsNotExist(statErr) {
		if exe, _, err := a.autostartTarget(); err == nil {
			a.removeLegacyAutostart(goos, home, exe)
		}
		return nil
	}
	if statErr != nil || !info.Mode().IsRegular() {
		return errors.New("refusing to remove an autostart entry not created by this app")
	}
	if goos == "windows" {
		exe, _, err := a.autostartTarget()
		if err != nil {
			return err
		}
		plan := commandPlan{
			Name: "powershell.exe",
			Args: []string{"-NoProfile", "-NonInteractive", "-Command", autostartRemovePS},
			Env: []string{
				"DEVICE_SHARE_AUTOSTART_LINK=" + path,
				"DEVICE_SHARE_AUTOSTART_TARGET=" + exe,
			},
		}
		if err := autostartRunner(plan); err != nil {
			return errors.New("could not remove the startup shortcut, or it was not created by this app")
		}
		a.removeLegacyAutostart(goos, home, exe)
		return nil
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Contains(raw, []byte(autostartMarker)) {
		return errors.New("refusing to remove an autostart entry not created by this app")
	}
	if err := os.Remove(path); err != nil {
		return errors.New("could not remove the autostart entry")
	}
	if exe, _, err := a.autostartTarget(); err == nil {
		a.removeLegacyAutostart(goos, home, exe)
	}
	return nil
}

// PairingImage holds only tightly bounded RGBA pixels from a user-selected
// local file. It does not contain a path, file metadata, or an interpreted card.
type PairingImage struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	RGBA   string `json:"rgba"`
}

func (a *App) choosePairingImage(ctx context.Context, choose func() (string, error)) (*PairingImage, error) {
	if !a.pairImageMu.TryLock() {
		return nil, errors.New("a pairing image dialog is already open")
	}
	defer a.pairImageMu.Unlock()
	if ctx.Err() != nil {
		return nil, errors.New("pairing image selection cancelled")
	}
	path, err := choose()
	if err != nil {
		return nil, errors.New("could not choose a pairing PNG")
	}
	if path == "" {
		return nil, nil
	}
	if ctx.Err() != nil {
		return nil, errors.New("pairing image selection cancelled")
	}
	const maxImageBytes = 4 * 1024 * 1024
	before, err := os.Lstat(path)
	if !filepath.IsAbs(path) || err != nil || !before.Mode().IsRegular() || before.Size() < 24 || before.Size() > maxImageBytes {
		return nil, errors.New("choose a regular pairing PNG under 4 MiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("could not open the selected pairing PNG")
	}
	defer file.Close()
	unchanged := func(fi os.FileInfo, err error) bool {
		return err == nil && fi.Mode().IsRegular() && os.SameFile(before, fi) && before.Size() == fi.Size() && before.ModTime().Equal(fi.ModTime())
	}
	if !unchanged(file.Stat()) {
		return nil, errors.New("selected pairing PNG changed; choose it again")
	}
	data, err := io.ReadAll(io.LimitReader(file, before.Size()+1))
	if err != nil || int64(len(data)) != before.Size() || !unchanged(file.Stat()) || ctx.Err() != nil {
		return nil, errors.New("could not read the selected pairing PNG")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 1024 || cfg.Height > 1024 {
		return nil, errors.New("choose a valid pairing PNG no larger than 1,024 × 1,024 pixels")
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil || decoded.Bounds().Dx() != cfg.Width || decoded.Bounds().Dy() != cfg.Height || ctx.Err() != nil {
		return nil, errors.New("could not decode the selected pairing PNG")
	}
	// Composite transparency over white just as a printed QR would appear.
	pixels := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
	draw.Draw(pixels, pixels.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(pixels, pixels.Bounds(), decoded, decoded.Bounds().Min, draw.Over)
	return &PairingImage{Width: cfg.Width, Height: cfg.Height, RGBA: base64.StdEncoding.EncodeToString(pixels.Pix)}, nil
}

var desktopDismissKey = regexp.MustCompile(`^[a-f0-9]{64}-[a-f0-9]{64}-(0|[1-9][0-9]{0,3})$`)
var desktopDismissDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

type desktopDismissItem struct {
	Key      string `json:"transfer_key"`
	Digest   string `json:"digest"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	Sender   string `json:"sender"`
	Received string `json:"received"`
}

func (a *App) dismissInboxRecord(ctx context.Context, key, digest string, confirm func(desktopDismissItem) (bool, error)) (bool, error) {
	if !desktopDismissKey.MatchString(key) || !desktopDismissDigest.MatchString(digest) {
		return false, errors.New("select an exact inbox record")
	}
	if !a.approvalMu.TryLock() {
		return false, errors.New("another item is being reviewed")
	}
	defer a.approvalMu.Unlock()
	find := func() (desktopDismissItem, error) {
		var rows []desktopDismissItem
		if err := a.call(ctx, http.MethodGet, "inbox", nil, &rows, requestOptions{replyLimit: 2 << 20, expectStatus: http.StatusOK}); err != nil {
			return desktopDismissItem{}, errors.New("inbox unavailable; reload before reviewing")
		}
		var found *desktopDismissItem
		for _, row := range rows {
			if row.Key != key {
				continue
			}
			if found != nil || row.Digest != digest || row.Size < 0 || row.Name == "" || len(row.Name) > 4096 || len(row.Path) > 4096 || len(row.Sender) > 256 || len(row.Kind) > 64 || len(row.Received) > 128 {
				return desktopDismissItem{}, errors.New("inbox record changed or is ambiguous; reload")
			}
			v := row
			found = &v
		}
		if found == nil {
			return desktopDismissItem{}, errors.New("inbox record is no longer available; reload")
		}
		return *found, nil
	}
	before, err := find()
	if err != nil {
		return false, err
	}
	ok, err := confirm(before)
	if err != nil {
		return false, errors.New("could not confirm inbox dismissal")
	}
	if !ok {
		return false, nil
	}
	after, err := find()
	if err != nil || after != before || ctx.Err() != nil {
		return false, errors.New("inbox record changed; reload")
	}
	var raw json.RawMessage
	err = a.call(ctx, http.MethodPost, "inbox/dismiss", map[string]string{"transfer_key": key, "expected_digest": digest}, &raw, requestOptions{replyLimit: 4096, expectStatus: http.StatusOK})
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, raw) != nil || compact.String() != `{"dismissed":true}` {
		return false, errors.New("inbox dismissal unconfirmed; reload before retrying")
	}
	return true, nil
}

type nativeQRLease struct {
	token   string
	ctx     context.Context
	cancel  context.CancelFunc
	started bool
}

func (a *App) reserveNativeQR(parent context.Context) (string, error) {
	a.nativeQRMu.Lock()
	defer a.nativeQRMu.Unlock()
	if old := a.nativeQR; old != nil {
		if old.started || old.ctx.Err() == nil {
			return "", errors.New("a native pairing scan is already open")
		}
		old.cancel()
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("could not reserve native camera")
	}
	ctx, cancel := context.WithTimeout(parent, 60*time.Second)
	if ctx.Err() != nil {
		cancel()
		return "", errors.New("native camera cancelled")
	}
	token := hex.EncodeToString(b[:])
	a.nativeQR = &nativeQRLease{token: token, ctx: ctx, cancel: cancel}
	return token, nil
}
func (a *App) cancelNativeQR(token string) {
	a.nativeQRMu.Lock()
	defer a.nativeQRMu.Unlock()
	if current := a.nativeQR; current != nil && current.token == token {
		current.cancel()
		if !current.started {
			a.nativeQR = nil
		}
	}
}
func (a *App) stopNativeQR() {
	a.nativeQRMu.Lock()
	defer a.nativeQRMu.Unlock()
	if current := a.nativeQR; current != nil {
		current.cancel()
		if !current.started {
			a.nativeQR = nil
		}
	}
}
func (a *App) runNativeQR(token string, confirm func() (bool, error), scan func(context.Context) (string, error)) (string, error) {
	a.nativeQRMu.Lock()
	current := a.nativeQR
	if current == nil || current.token != token || current.started || current.ctx.Err() != nil {
		a.nativeQRMu.Unlock()
		return "", errors.New("native camera reservation expired or closed")
	}
	current.started = true
	a.nativeQRMu.Unlock()
	defer func() {
		current.cancel()
		a.nativeQRMu.Lock()
		if a.nativeQR == current {
			a.nativeQR = nil
		}
		a.nativeQRMu.Unlock()
	}()
	ok, err := confirm()
	if err != nil {
		return "", errors.New("could not request native camera permission")
	}
	if !ok {
		return "", nil
	}
	if current.ctx.Err() != nil {
		return "", errors.New("native camera cancelled")
	}
	raw, err := scan(current.ctx)
	if current.ctx.Err() != nil {
		return "", errors.New("native camera cancelled or timed out")
	}
	if err != nil {
		return "", errors.New("native camera unavailable or scan failed; use a PNG or text")
	}
	if !validNativeQR(raw) {
		return "", errors.New("no supported pairing card scanned; use a PNG or text")
	}
	return raw, nil
}
func validNativeQR(raw string) bool {
	return len(raw) <= 1024 && strings.HasPrefix(raw, "deviceshare://pair?") && utf8.ValidString(raw) && strings.IndexFunc(raw, func(r rune) bool { return unicode.IsControl(r) }) == -1
}

func (a *App) findDesktopInboxRecord(ctx context.Context, key, digest string) (desktopDismissItem, error) {
	var rows []desktopDismissItem
	if err := a.call(ctx, http.MethodGet, "inbox", nil, &rows, requestOptions{replyLimit: 2 << 20, expectStatus: http.StatusOK}); err != nil {
		return desktopDismissItem{}, errors.New("inbox unavailable; reload before reviewing")
	}
	var found *desktopDismissItem
	for _, row := range rows {
		if row.Key != key {
			continue
		}
		if found != nil || row.Digest != digest || row.Size < 0 || row.Name == "" || len(row.Name) > 4096 || len(row.Path) > 4096 || len(row.Sender) > 256 || len(row.Kind) > 64 || len(row.Received) > 128 {
			return desktopDismissItem{}, errors.New("inbox record changed or is ambiguous; reload")
		}
		v := row
		found = &v
	}
	if found == nil {
		return desktopDismissItem{}, errors.New("inbox record is no longer available; reload")
	}
	return *found, nil
}

func forwardManagedItem(item desktopDismissItem) bool {
	local := filepath.FromSlash(item.Path)
	prefix := "inbox" + string(filepath.Separator)
	if !strings.HasPrefix(local, prefix) || filepath.Clean(local) != local {
		return false
	}
	rel := strings.TrimPrefix(local, prefix)
	if rel == "." || !filepath.IsLocal(rel) {
		return false
	}
	switch item.Kind {
	case "file":
		return item.Size >= 0 && item.Size <= 512<<20
	case "text", "url", "clipboard":
		return item.Size >= 0 && item.Size <= 1<<20
	default:
		return false
	}
}
func (a *App) checkDesktopForwardPeer(ctx context.Context, name, pin string) error {
	var peers []struct {
		Name        string `json:"name"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := a.call(ctx, http.MethodGet, "peers", nil, &peers, requestOptions{replyLimit: 1 << 20, expectStatus: http.StatusOK}); err != nil {
		return errors.New("trusted destination unavailable; select it again")
	}
	matches := 0
	for _, p := range peers {
		if p.Name == name {
			if p.Fingerprint != pin {
				return errors.New("trusted destination changed; select it again")
			}
			matches++
		}
	}
	if matches != 1 {
		return errors.New("trusted destination unavailable; select it again")
	}
	return nil
}

// Native forwarding is an exact managed-inbox record operation, never a
// filesystem path or arbitrary send supplied by the WebView.
func (a *App) forwardInboxRecord(ctx context.Context, key, digest, peer, pin string, confirm func(desktopDismissItem) (bool, error)) (string, error) {
	if !desktopDismissKey.MatchString(key) || !desktopDismissDigest.MatchString(digest) || !desktopDismissDigest.MatchString(pin) || !validPeerName(peer) {
		return "", errors.New("select an exact inbox record and trusted destination")
	}
	if !a.approvalMu.TryLock() {
		return "", errors.New("another item is being reviewed")
	}
	defer a.approvalMu.Unlock()
	find := func() (desktopDismissItem, error) {
		item, err := a.findDesktopInboxRecord(ctx, key, digest)
		if err != nil {
			return desktopDismissItem{}, err
		}
		if !forwardManagedItem(item) {
			return desktopDismissItem{}, errors.New("this item is not a supported managed-inbox source; choose a local file explicitly")
		}
		if err := a.checkDesktopForwardPeer(ctx, peer, pin); err != nil {
			return desktopDismissItem{}, err
		}
		return item, nil
	}
	before, err := find()
	if err != nil {
		return "", err
	}
	ok, err := confirm(before)
	if err != nil {
		return "", errors.New("could not confirm inbox forward")
	}
	if !ok {
		return "", nil
	}
	after, err := find()
	if err != nil || after != before || ctx.Err() != nil {
		return "", errors.New("inbox record or trusted destination changed; review again")
	}
	var raw json.RawMessage
	err = a.call(ctx, http.MethodPost, "inbox/forward", map[string]string{"transfer_key": key, "expected_digest": digest, "peer": peer, "target_fingerprint": pin}, &raw, requestOptions{timeout: 30 * time.Second, replyLimit: 4096, expectStatus: http.StatusAccepted})
	var receipt struct {
		ID string `json:"transfer_id"`
	}
	var compact bytes.Buffer
	if err != nil || json.Unmarshal(raw, &receipt) != nil || !desktopDismissDigest.MatchString(receipt.ID) || json.Compact(&compact, raw) != nil ||
		compact.String() != fmt.Sprintf(`{"transfer_id":"%s"}`, receipt.ID) {
		return "", errors.New("inbox forward unconfirmed; check the queue before retrying")
	}
	return receipt.ID, nil
}
