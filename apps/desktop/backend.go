package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type App struct {
	daemon  string
	startMu sync.Mutex
	clip    clipboardSession
	quick   bool
	state   string
	ctx     context.Context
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

func (a *App) request(ctx context.Context, method, route string, payload any, result any) error {
	if a.state == "" {
		return errors.New("select the daemon state directory")
	}
	rawAddr, err := os.ReadFile(filepath.Join(a.state, "control.addr"))
	if err != nil {
		return errors.New("local daemon could not be reached; check the state directory and start the daemon")
	}
	addr := strings.TrimSpace(string(rawAddr))
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return errors.New("invalid local daemon address")
	}
	ip := net.ParseIP(host)
	p, err := strconv.Atoi(port)
	if ip == nil || !ip.IsLoopback() || err != nil || p < 1 || p > 65535 {
		return errors.New("refusing a non-loopback daemon address")
	}
	t, err := os.ReadFile(filepath.Join(a.state, "control.token"))
	if err != nil {
		return errors.New("cannot read the local daemon credential")
	}
	token := strings.TrimSpace(string(t))
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return errors.New("invalid local daemon credential")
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
	client := http.Client{
		Timeout:       4 * time.Second,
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("daemon rejected the request (HTTP %d)", resp.StatusCode)
	}
	if result == nil {
		return nil
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return errors.New("cannot read daemon response")
	}
	if len(raw) > limit {
		return errors.New("daemon response exceeded size limit")
	}
	if err := json.Unmarshal(raw, result); err != nil {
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

// clipboardSession holds only in-memory hashes, never clipboard history.
type clipboardSession struct {
	mu        sync.Mutex
	peer, pin string
	recent    [16][32]byte
	next      int
}

func (c *clipboardSession) remember(text string) bool {
	hash := sha256.Sum256([]byte(text))
	for _, old := range c.recent {
		if old == hash {
			return false
		}
	}
	c.recent[c.next] = hash
	c.next = (c.next + 1) % len(c.recent)
	return true
}

func (c *clipboardSession) start(peer, pin, baseline string) error {
	if peer == "" || len(pin) != 64 {
		return errors.New("select a trusted device")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.peer, c.pin = peer, pin
	c.recent = [16][32]byte{}
	c.next = 0
	c.remember(baseline)
	return nil
}

func (a *App) StopClipboardForwarding() {
	c := &a.clip
	c.mu.Lock()
	defer c.mu.Unlock()
	c.peer, c.pin = "", ""
	c.recent = [16][32]byte{}
	c.next = 0
}

func forwardableClipboard(text string) bool {
	if len(text) == 0 || len(text) > 4096 || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return false
	}
	upper := strings.ToUpper(text)
	return !(strings.Contains(upper, "-----BEGIN ") && strings.Contains(upper, "PRIVATE KEY-----"))
}

func (a *App) forwardClipboard(read func() (string, error)) error {
	c := &a.clip
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.peer == "" {
		return nil
	}
	text, err := read()
	if err != nil {
		return err
	}
	if !forwardableClipboard(text) || !c.remember(text) {
		return nil
	}
	return a.request(context.Background(), http.MethodPost, "send", map[string]string{
		"peer": c.peer, "target_fingerprint": c.pin, "kind": "clipboard", "text": text,
	}, nil)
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

func (a *App) QuickShare() bool { return a.quick }

func (a *App) CanStartDaemon() bool { return a.state != "" && filepath.IsAbs(a.daemon) }
func (a *App) StartLocalDaemon() error {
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
		return nil
	}
	info, err := os.Stat(a.daemon)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("configured daemon executable is unavailable")
	}
	cmd := exec.Command(a.daemon, "--state", state, "--listen", "127.0.0.1:0")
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
				return nil
			}
		case <-done:
			return errors.New("daemon exited during startup; check your existing service or start it in a terminal")
		case <-ctx.Done():
			return errors.New("daemon startup was not confirmed; use Retry before trying to start it again")
		}
	}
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
