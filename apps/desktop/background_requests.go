package main

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type requestWatcher struct {
	mu      sync.Mutex
	started bool
	seen    map[string]struct{}
	sent    []time.Time
	notify  func(string, string) error
	app     *App
	hidden  atomic.Bool
}

func hideOnClose(quit, engine, receiving bool) bool { return !quit && engine && receiving }

func newRequestWatcher(app *App) *requestWatcher {
	return &requestWatcher{seen: make(map[string]struct{}), notify: app.Notify, app: app}
}

func (w *requestWatcher) start() {
	w.mu.Lock()
	if w.started {
		w.mu.Unlock()
		return
	}
	w.started = true
	w.mu.Unlock()
	go w.run()
}

type backgroundHome struct {
	Revision  string `json:"revision"`
	Listening struct {
		On bool `json:"on"`
	} `json:"listening"`
	Incoming []struct {
		ID    string `json:"id"`
		Peer  string `json:"peer"`
		State string `json:"state"`
		Files int    `json:"files"`
	} `json:"incoming"`
	Pairing *struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		State    string `json:"state"`
		Incoming bool   `json:"incoming"`
	} `json:"pairing"`
}

func (w *requestWatcher) run() {
	since, delay := "", time.Second
	for {
		raw, err := w.app.Home(since, true)
		var h backgroundHome
		if err == nil && json.Unmarshal(raw, &h) == nil {
			w.process(h)
			since, delay = h.Revision, time.Second
			continue
		}
		select {
		case <-w.app.ctx.Done():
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
	if w.hidden.Load() && h.Listening.On {
		w.requests(h)
	}
}

func (w *requestWatcher) requests(h backgroundHome) {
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
	if p := h.Pairing; p != nil && p.Incoming && p.State == "compare" {
		w.send("pairing:"+p.ID, p.Name, "wants to pair with you")
	}
}

func (w *requestWatcher) send(id, peer, message string) {
	name, ok := cleanNotificationText(peer, 60)
	if !ok {
		name = "A device"
	}
	w.mu.Lock()
	if _, ok := w.seen[id]; ok {
		w.mu.Unlock()
		return
	}
	now := time.Now()
	cut := now.Add(-time.Hour)
	kept := w.sent[:0]
	for _, at := range w.sent {
		if at.After(cut) {
			kept = append(kept, at)
		}
	}
	w.sent = kept
	if len(w.sent) >= 8 {
		w.mu.Unlock()
		return
	}
	w.seen[id] = struct{}{}
	w.sent = append(w.sent, now)
	w.mu.Unlock()
	_ = w.notify("MeDrop", name+" "+message)
}
