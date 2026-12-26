package main

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const (
	requestNotificationCap = 8
	requestSeenCap         = 512
)

type requestWatcher struct {
	mu            sync.Mutex
	runCancel     context.CancelFunc
	seen          map[string]struct{}
	seenOrder     []string
	sent          []time.Time
	app           *App
	home          func(context.Context, string, bool) (json.RawMessage, error)
	notify        func(string, string, string)
	hidden        atomic.Bool
	closed        atomic.Bool // hidden by the close button; some web views never notice
	resumePending atomic.Bool
}

type backgroundHome struct {
	Revision  string               `json:"revision"`
	Listening backgroundListening  `json:"listening"`
	Incoming  []backgroundIncoming `json:"incoming"`
	SyncAsks  []backgroundSyncAsk  `json:"sync_asks"`
	Pairing   *backgroundPairing   `json:"pairing"`
	Received  []backgroundReceived `json:"received"`
	Guest     *struct{}            `json:"guest"` // a page for a phone without the app is open
}

// canArrive: a person showing the code for a phone expects something, also
// when nobody else can send here.
func (h backgroundHome) canArrive() bool { return h.Listening.On || h.Guest != nil }

type backgroundListening struct {
	On bool `json:"on"`
}
type backgroundIncoming struct {
	ID    string `json:"id"`
	Peer  string `json:"peer"`
	State string `json:"state"`
	Files int    `json:"files"`
}
type backgroundSyncAsk struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
type backgroundPairing struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Incoming bool   `json:"incoming"`
}
type backgroundReceived struct {
	TransferKey string `json:"transfer_key"`
	Kind        string `json:"kind"`
	Sender      string `json:"sender"`
}

func hideOnClose(quit, engine, receiving bool) bool { return !quit && engine && receiving }

// stopEngineOnExit: closing keeps files moving, quitting is off. On a Mac the
// close button only hides, so every exit is a quit. An engine started from a
// terminal is not ours to stop.
func stopEngineOnExit(started, quit bool, goos string) bool {
	return started && (quit || goos == "darwin")
}

func newRequestWatcher(app *App) *requestWatcher {
	return &requestWatcher{app: app, seen: make(map[string]struct{}), home: app.fetchHome, notify: app.sendRequestNotification}
}

func (w *requestWatcher) setHidden(hidden bool) {
	if w.app.ctx == nil {
		return
	}
	hidden = hidden || w.closed.Load() || platformWindowHidden(w.app.ctx)
	w.setHiddenKnown(hidden)
}

func (w *requestWatcher) setHiddenKnown(hidden bool) {
	w.mu.Lock()
	wasHidden := w.hidden.Load()
	w.hidden.Store(hidden)
	if hidden && w.runCancel == nil {
		ctx, cancel := context.WithCancel(w.app.ctx)
		w.runCancel = cancel
		go w.run(ctx)
	} else if !hidden && w.runCancel != nil {
		w.runCancel()
		w.runCancel = nil
		if wasHidden {
			w.resumePending.Store(true)
		}
	}
	w.mu.Unlock()
}

func (w *requestWatcher) stop() {
	w.mu.Lock()
	if w.runCancel != nil {
		w.runCancel()
		w.runCancel = nil
	}
	w.hidden.Store(false)
	w.mu.Unlock()
}

func (w *requestWatcher) consumeResume() bool { return w.resumePending.Swap(false) }

func (w *requestWatcher) run(ctx context.Context) {
	since, delay, first := "", time.Second, true
	for {
		if ctx.Err() != nil {
			return
		}
		raw, err := w.home(ctx, since, true)
		var h backgroundHome
		if err == nil && json.Unmarshal(raw, &h) == nil {
			if first {
				// These arrived while the window was open.
				w.rememberReceived(h)
				first = false
			}
			w.process(h)
			since, delay = h.Revision, time.Second
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = nextWatchDelay(delay)
		since = ""
	}
}

func nextWatchDelay(delay time.Duration) time.Duration {
	if delay >= 15*time.Second {
		return 30 * time.Second
	}
	return delay * 2
}

func (w *requestWatcher) process(h backgroundHome) {
	if !w.hidden.Load() || !h.canArrive() {
		return
	}
	for _, n := range h.Incoming {
		if n.State != "pending" {
			continue
		}
		body := "wants to send an item"
		if n.Files > 1 {
			body = fmt.Sprintf("wants to send %d items", n.Files)
		}
		w.send("transfer:"+n.ID, n.Peer, body)
	}
	for _, ask := range h.SyncAsks {
		w.send("sync:"+ask.ID, ask.Label, "wants to sync a folder")
	}
	if p := h.Pairing; p != nil && p.Incoming && p.State == "compare" {
		w.send("pairing:"+p.ID, p.Name, "wants to connect")
	}
	type receivedGroup struct {
		sender string
		files  int
	}
	groups := make(map[string]receivedGroup)
	for _, item := range h.Received {
		if item.TransferKey == "" {
			continue
		}
		group := groups[item.TransferKey]
		if group.sender == "" {
			group.sender = item.Sender
		}
		if item.Kind == "file" {
			group.files++
		}
		groups[item.TransferKey] = group
	}
	for key, group := range groups {
		id := "received:" + key
		message := "sent you text"
		if group.files > 1 {
			message = fmt.Sprintf("sent you %d files", group.files)
		} else if group.files == 1 {
			message = "sent you a file"
		}
		w.send(id, group.sender, message)
	}
}

func (w *requestWatcher) rememberReceived(h backgroundHome) {
	for _, item := range h.Received {
		if item.TransferKey != "" {
			w.remember("received:" + item.TransferKey)
		}
	}
}

func (w *requestWatcher) remember(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.seen[id]; ok {
		return false
	}
	w.seen[id] = struct{}{}
	w.seenOrder = append(w.seenOrder, id)
	if len(w.seenOrder) > requestSeenCap {
		delete(w.seen, w.seenOrder[0])
		w.seenOrder = w.seenOrder[1:]
	}
	return true
}

func (w *requestWatcher) send(id, peer, message string) {
	if !w.app.notificationsEnabled.Load() || !w.remember(id) {
		return
	}
	name, ok := cleanNotificationText(peer, 60)
	if !ok {
		name = "A device"
	}
	now := time.Now()
	w.mu.Lock()
	cut := now.Add(-time.Hour)
	kept := w.sent[:0]
	for _, at := range w.sent {
		if at.After(cut) {
			kept = append(kept, at)
		}
	}
	w.sent = kept
	if len(w.sent) >= requestNotificationCap {
		w.mu.Unlock()
		return
	}
	w.sent = append(w.sent, now)
	w.mu.Unlock()
	w.notify(id, "MeDrop", name+" "+message)
}
