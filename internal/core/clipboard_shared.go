package core

// The shared clipboard: with the switch on, what is copied on one of a
// person's own devices can be pasted on the others that have it on too. The
// engine never touches a system clipboard; apps report copies and take what
// arrived. Content is kept in memory only and reaches neither Received nor
// history.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"deviceshare/internal/clipboard"
)

const (
	sharedClipboardPath     = "/v1/clipboard/shared"
	peerSharedClipboardPath = "/peer/v1/clipboard/shared"

	sharedKindHeader  = "X-Clipboard-Kind"
	sharedOrderHeader = "X-Clipboard-Order"
	sharedAgeHeader   = "X-Clipboard-Age"

	sharedSwitchFile = "clipboard-shared"
	sharedMaxPeers   = 32
	// Copies closer together than this count as made at the same time.
	sharedSameTime = time.Second
	sharedPollWait = 20 * time.Second
	// Order numbers count copies, so anything near this is not a real one.
	sharedMaxOrder = 1 << 53
	// A 1 MB text or an 8 MB picture, encoded as JSON.
	sharedControlLimit = 12 << 20
)

// A copy older than this is no longer sent to a device that was away.
var sharedFresh = 2 * time.Minute

// sharedItem is the newest copy this device knows of. order counts copies
// across the devices and from breaks ties, so every device picks the same
// winner. Devices never compare clocks: only ages, each measured by itself.
type sharedItem struct {
	order     uint64
	from      string    // pin of the device it was copied on
	at        time.Time // when it was copied, on this device's clock
	kind      string    // empty: something that is not shared
	data      []byte
	digest    [32]byte
	restamped int
}

func (a sharedItem) after(b sharedItem) bool {
	return a.order > b.order || a.order == b.order && a.from > b.from
}

// replaces also refuses a copy that is clearly older than the one held,
// whatever its number says: a device that was away counts behind.
func (a sharedItem) replaces(b sharedItem) bool {
	return a.after(b) && b.at.Sub(a.at) <= sharedSameTime
}

// Wall-clock time: the monotonic clock stops while a computer sleeps, which
// would make an old copy look new after waking.
func sharedNow() time.Time { return time.Now().Round(0) }

type sharedLast struct {
	From string    `json:"from"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
}

type sharedView struct {
	On   bool        `json:"on"`
	Last *sharedLast `json:"last,omitempty"`
}

// sharedContent is one copy as apps see it. N counts copies that arrived.
type sharedContent struct {
	On      bool   `json:"on"`
	N       int64  `json:"n"`
	From    string `json:"from,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Text    string `json:"text,omitempty"`
	Picture []byte `json:"picture,omitempty"`
}

// sharedClipboard is guarded by daemon.mu.
type sharedClipboard struct {
	loaded, on, locked bool
	clock              uint64
	item               sharedItem
	last               *sharedLast
	got                int64
	changed            chan struct{} // replaced on every change
	stop               context.CancelFunc
}

func (d *daemon) sharedLocked() *sharedClipboard {
	s := &d.shared
	if !s.loaded {
		s.loaded, s.changed = true, make(chan struct{})
		_, err := os.Lstat(filepath.Join(d.dir, sharedSwitchFile))
		s.on = err == nil
	}
	return s
}

func (s *sharedClipboard) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *sharedClipboard) stopSending() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
}

// sharedPeerLocked reports whether a paired device may exchange the clipboard
// right now. It is asked again before every send, receipt and hand-over, so
// removing a device, its permission or "mine" stops it at once.
func (d *daemon) sharedPeerLocked(pin string) (Peer, bool) {
	name, p, ok := d.findPeerByFingerprintLocked(pin)
	_, blocked := d.data.BlockedPeers[pin]
	return p, ok && !blocked && p.allows("clipboard") && !d.requiresIncomingApprovalLocked(name, pin)
}

func (d *daemon) sharedPeersLocked() []Peer {
	var out []Peer
	for _, p := range d.data.Peers {
		if q, ok := d.sharedPeerLocked(p.Fingerprint); ok && len(out) < sharedMaxPeers {
			out = append(out, q)
		}
	}
	return out
}

func (d *daemon) setSharedClipboard(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sharedLocked()
	path := filepath.Join(d.dir, sharedSwitchFile)
	if on {
		if err := atomic(path, []byte("on\n")); err != nil {
			return err
		}
	} else {
		// Stop first: a failed delete must not leave it sharing.
		s.stopSending()
		s.item, s.last = sharedItem{}, nil
		s.on = false
		s.notify()
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	s.on = true
	s.notify()
	return nil
}

// copiedShared records that the person copied something here. Anything not
// shareable still takes its place in the order, so an older copy from another
// device cannot replace it.
func (d *daemon) copiedShared(kind string, data []byte) {
	kind = clipboard.SharedKind(kind, data)
	digest := sha256.Sum256(data)
	own := d.ownPin()
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.sharedLocked()
	if !s.on {
		return
	}
	if s.locked {
		kind = ""
	}
	// Something received is never sent back.
	if kind != "" && s.item.kind != "" && s.item.from != own && s.item.digest == digest {
		return
	}
	s.clock++
	s.item = sharedItem{order: s.clock, from: own, at: sharedNow(), kind: kind}
	if kind != "" {
		s.item.data, s.item.digest = data, digest
	}
	d.pushSharedLocked()
}

// pushSharedLocked sends the newest copy to the person's other devices and
// gives up on the one before it.
func (d *daemon) pushSharedLocked() {
	s := &d.shared
	s.stopSending()
	item := s.item
	if item.kind == "" || d.runCtx == nil || d.runCtx.Err() != nil {
		return
	}
	ctx, cancel := context.WithDeadline(d.runCtx, item.at.Add(sharedFresh))
	s.stop = cancel
	for _, p := range d.sharedPeersLocked() {
		d.background.Go(func() {
			// Not a queue: only the newest copy, until it is too old.
			for wait := 500 * time.Millisecond; !d.sendShared(ctx, p.Fingerprint, item); wait = min(2*wait, 8*time.Second) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(wait):
				}
			}
		})
	}
}

// sendShared reports whether there is nothing more to do for this device.
func (d *daemon) sendShared(ctx context.Context, pin string, item sharedItem) bool {
	current := func() (Peer, bool, bool) {
		d.mu.Lock()
		defer d.mu.Unlock()
		s := &d.shared
		p, ok := d.sharedPeerLocked(pin)
		return p, ok && s.on && s.item.order == item.order && s.item.from == item.from && ctx.Err() == nil && time.Since(item.at) < sharedFresh, s.locked
	}
	p, ok, locked := current()
	if !ok || locked {
		return !ok
	}
	route := d.probePeer(ctx, d.peerRoutes(p), pin, func(f func()) { go f() })
	if !route.ready {
		return false
	}
	if _, ok, locked := current(); !ok || locked {
		return !ok
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, peerURL(route.route, peerSharedClipboardPath), bytes.NewReader(item.data))
	if err != nil {
		return true
	}
	req.GetBody = nil
	req.Header.Set(sharedKindHeader, item.kind)
	req.Header.Set(sharedOrderHeader, strconv.FormatUint(item.order, 10))
	req.Header.Set(sharedAgeHeader, strconv.FormatInt(time.Since(item.at).Milliseconds(), 10))
	// The other side checks its consent before asking for the content, so a
	// device with the switch off never receives it.
	req.Header.Set("Expect", "100-continue")
	client, tr := d.clipboardPeerClient(pin)
	defer tr.CloseIdleConnections()
	tr.ExpectContinueTimeout = 20 * time.Second
	client.Timeout = 30 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// Refused, or an older version without this: asking again will not help.
		return resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests
	}
	var reply sharedReply
	if json.NewDecoder(io.LimitReader(resp.Body, 256)).Decode(&reply) != nil || reply.Order >= sharedMaxOrder {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &d.shared
	s.clock = max(s.clock, reply.Order)
	// This device missed copies while away or restarted, so its count is
	// behind although its copy is clearly the newer one: number it again.
	if !reply.Applied && s.on && s.item.order == item.order && s.item.from == item.from && s.item.restamped < 3 &&
		reply.Order >= item.order && time.Duration(reply.Age)*time.Millisecond > time.Since(item.at)+sharedSameTime {
		s.clock++
		s.item.order = s.clock
		s.item.restamped++
		d.pushSharedLocked()
	}
	return true
}

type sharedReply struct {
	Applied bool   `json:"applied"`
	Order   uint64 `json:"order"`
	Age     int64  `json:"age_ms"` // of the copy the receiver holds
}

// takeSharedLocked makes a copy from another device the newest one here.
func (d *daemon) takeSharedLocked(item sharedItem, peer Peer) {
	s := &d.shared
	s.stopSending()
	s.clock = max(s.clock, item.order)
	s.item = item
	s.got++
	s.last = &sharedLast{From: peerDisplayLabel(peer, true), At: time.Now().UTC(), Kind: item.kind}
	if item.kind != "picture" {
		d.clipboardSourceGate.ObserveRemote(time.Now(), string(item.data))
	}
	s.notify()
}

// parseSharedItem reads one copy off the wire. The device it came from is the
// one on the connection, never anything it says.
func parseSharedItem(h http.Header, body io.Reader, pin string) (sharedItem, bool) {
	order, err := strconv.ParseUint(h.Get(sharedOrderHeader), 10, 64)
	if err != nil || order == 0 || order >= sharedMaxOrder {
		return sharedItem{}, false
	}
	age, err := strconv.ParseInt(h.Get(sharedAgeHeader), 10, 64)
	if err != nil || age < 0 || age >= sharedFresh.Milliseconds() {
		return sharedItem{}, false
	}
	limit := clipboard.SharedTextLimit
	if h.Get(sharedKindHeader) == "picture" {
		limit = clipboard.SharedPictureLimit
	}
	data, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
	if err != nil || len(data) > limit {
		return sharedItem{}, false
	}
	kind := clipboard.SharedKind(h.Get(sharedKindHeader), data)
	if kind == "" {
		return sharedItem{}, false
	}
	return sharedItem{order: order, from: pin, at: sharedNow().Add(-time.Duration(age) * time.Millisecond), kind: kind, data: data, digest: sha256.Sum256(data)}, true
}

// receiveSharedClipboard takes a copy from one of the person's devices (POST)
// or hands it the one made here (GET).
func (d *daemon) receiveSharedClipboard(w http.ResponseWriter, r *http.Request, pin string) {
	w.Header().Set("Cache-Control", "no-store")
	allowed := func() (Peer, bool) {
		p, ok := d.sharedPeerLocked(pin)
		return p, ok && d.sharedLocked().on
	}
	d.mu.Lock()
	_, ok := allowed()
	d.mu.Unlock()
	if !ok {
		// Answered before the body is read: see Expect above.
		http.Error(w, "clipboard is not shared with this device", http.StatusForbidden)
		return
	}
	select {
	case d.inbound <- struct{}{}:
		defer func() { <-d.inbound }()
	default:
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	if r.Method == http.MethodGet {
		own := d.ownPin()
		d.mu.Lock()
		s := d.sharedLocked()
		item, locked := s.item, s.locked
		_, ok = allowed()
		d.mu.Unlock()
		// Only what was copied here: nothing received is passed on.
		if !ok || locked || item.from != own || item.kind == "" || time.Since(item.at) >= sharedFresh {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set(sharedKindHeader, item.kind)
		w.Header().Set(sharedOrderHeader, strconv.FormatUint(item.order, 10))
		w.Header().Set(sharedAgeHeader, strconv.FormatInt(time.Since(item.at).Milliseconds(), 10))
		w.Header().Set("Content-Type", "application/octet-stream")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(20 * time.Second))
		_, _ = w.Write(item.data)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(20 * time.Second))
	item, ok := parseSharedItem(r.Header, r.Body, pin)
	if !ok {
		http.Error(w, "not a clipboard copy", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	peer, ok := allowed() // the switch or the trust may have changed midway
	if !ok {
		http.Error(w, "clipboard is not shared with this device", http.StatusForbidden)
		return
	}
	s := &d.shared
	applied := item.replaces(s.item)
	if applied {
		d.takeSharedLocked(item, peer)
	}
	var age time.Duration
	if !s.item.at.IsZero() {
		age = time.Since(s.item.at)
	}
	emit(w, sharedReply{Applied: applied, Order: s.item.order, Age: age.Milliseconds()})
}

// fetchShared asks the person's devices for what was copied on them, for an
// app that was not open to receive it.
func (d *daemon) fetchShared(ctx context.Context) {
	d.mu.Lock()
	var peers []Peer
	if d.sharedLocked().on {
		peers = d.sharedPeersLocked()
	}
	d.mu.Unlock()
	found := make(chan sharedItem, len(peers))
	for _, p := range peers {
		go func() { found <- d.fetchSharedFrom(ctx, p) }()
	}
	var newest sharedItem
	for range peers {
		if item := <-found; item.kind != "" && item.at.After(newest.at) {
			newest = item
		}
	}
	if newest.kind == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := &d.shared
	peer, ok := d.sharedPeerLocked(newest.from)
	same := s.item.from == newest.from && s.item.order == newest.order
	if ok && s.on && !same && (newest.replaces(s.item) || newest.at.Sub(s.item.at) > sharedSameTime) {
		d.takeSharedLocked(newest, peer)
	}
}

func (d *daemon) fetchSharedFrom(ctx context.Context, p Peer) sharedItem {
	route := d.probePeer(ctx, d.peerRoutes(p), p.Fingerprint, func(f func()) { go f() })
	if !route.ready {
		return sharedItem{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerURL(route.route, peerSharedClipboardPath), nil)
	if err != nil {
		return sharedItem{}
	}
	client, tr := d.clipboardPeerClient(p.Fingerprint)
	defer tr.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return sharedItem{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return sharedItem{}
	}
	item, _ := parseSharedItem(resp.Header, resp.Body, p.Fingerprint)
	return item
}

// sharedContentLocked is the newest copy from another device, if it may still
// be handed to an app.
func (d *daemon) sharedContentLocked(own string) sharedContent {
	s := d.sharedLocked()
	out := sharedContent{On: s.on, N: s.got}
	p, ok := d.sharedPeerLocked(s.item.from)
	if !s.on || !ok || s.item.from == own || s.item.kind == "" {
		return out
	}
	out.From, out.Kind = peerDisplayLabel(p, true), s.item.kind
	if s.item.kind == "picture" {
		out.Picture = s.item.data
	} else {
		out.Text = string(s.item.data)
	}
	return out
}

// nextSharedClipboard waits until the count of arrived copies differs from the
// caller's. Without one it answers at once, with no content.
func (d *daemon) nextSharedClipboard(w http.ResponseWriter, r *http.Request) {
	after, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	if err != nil || after < 0 {
		after = -1
	}
	own := d.ownPin()
	timeout := time.NewTimer(sharedPollWait)
	defer timeout.Stop()
	for waited := false; ; {
		d.mu.Lock()
		s := d.sharedLocked()
		if !s.on || s.got != after || waited {
			out := sharedContent{On: s.on, N: s.got}
			// An old copy must not replace what was copied here since.
			if after >= 0 && s.got > after && time.Since(s.item.at) < sharedFresh {
				out = d.sharedContentLocked(own)
			}
			d.mu.Unlock()
			emit(w, out)
			return
		}
		changed := s.changed
		d.mu.Unlock()
		select {
		case <-changed:
		case <-timeout.C:
			waited = true
		case <-r.Context().Done():
			return
		case <-d.runCtx.Done():
			return
		}
	}
}

// controlSharedClipboard serves the local app:
//
//	GET, POST ""  the switch: {"on":bool} -> {"on","last":{"from","at","kind"}}
//	POST /copy    something was copied here: {"kind":"text|picture|other","text","picture"}
//	POST /locked  {"locked":bool}: nothing is sent from a locked screen
//	GET  /next    ?after=N waits for a copy from another device
//	POST /take    ask the other devices, then return the newest copy from one
func (d *daemon) controlSharedClipboard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	op := r.Method + " " + strings.TrimPrefix(r.URL.Path, sharedClipboardPath)
	read := func(v any) bool {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, sharedControlLimit))
		dec.DisallowUnknownFields()
		if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return false
		}
		return true
	}
	switch op {
	case "GET ", "POST ":
		if r.Method == http.MethodPost {
			var q struct {
				On *bool `json:"on"`
			}
			if !read(&q) {
				return
			}
			if q.On == nil {
				http.Error(w, "invalid payload", http.StatusBadRequest)
				return
			}
			if d.setSharedClipboard(*q.On) != nil {
				http.Error(w, "could not save the setting", http.StatusInternalServerError)
				return
			}
		}
	case "POST /copy":
		var q struct {
			Kind    string `json:"kind"`
			Text    string `json:"text"`
			Picture []byte `json:"picture"`
		}
		if !read(&q) {
			return
		}
		switch q.Kind {
		case "text":
			d.copiedShared("text", []byte(q.Text))
		case "picture":
			d.copiedShared("picture", q.Picture)
		case "other":
			d.copiedShared("", nil)
		default:
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
	case "POST /locked":
		var q struct {
			Locked bool `json:"locked"`
		}
		if !read(&q) {
			return
		}
		d.mu.Lock()
		d.sharedLocked().locked = q.Locked
		d.mu.Unlock()
	case "GET /next":
		d.nextSharedClipboard(w, r)
		return
	case "POST /take":
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		d.fetchShared(ctx)
		own := d.ownPin()
		d.mu.Lock()
		out := d.sharedContentLocked(own)
		d.mu.Unlock()
		emit(w, out)
		return
	default:
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	d.mu.Lock()
	s := d.sharedLocked()
	view := sharedView{On: s.on, Last: s.last}
	d.mu.Unlock()
	emit(w, view)
}
