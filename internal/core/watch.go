package core

import (
	"context"
	"net/http"
	"time"
)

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

func (d *daemon) controlWatch(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		d.mu.Lock()
		defer d.mu.Unlock()
		a := []SyncWatch{}
		for _, v := range d.data.Watches {
			a = append(a, v)
		}
		emit(w, a)
		return
	}
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	var q struct {
		ID       string `json:"id"`
		Action   string `json:"action"`
		Peer     string `json:"peer"`
		Grant    string `json:"grant"`
		Source   string `json:"source"`
		Interval int    `json:"interval_seconds"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.Action == "add" {
		if q.Interval < 60 || q.Interval > 86400 || !grantName.MatchString(q.Grant) {
			http.Error(w, "invalid grant or interval (60..86400 seconds)", 400)
			return
		}
		abs, e := localSyncRoot(q.Source)
		if e != nil {
			http.Error(w, e.Error(), 400)
			return
		}
		q.Source = abs
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.data.Watches == nil {
		d.data.Watches = map[string]SyncWatch{}
	}
	old, exists := d.data.Watches[q.ID]
	v := old
	switch q.Action {
	case "add":
		p, ok := d.data.Peers[q.Peer]
		if !ok || len(d.data.Watches) >= 32 {
			http.Error(w, "unknown peer or watch limit", 400)
			return
		}
		q.ID = random()
		exists = false
		v = SyncWatch{ID: q.ID, Peer: q.Peer, Grant: q.Grant, Source: q.Source, Fingerprint: p.Fingerprint, Interval: q.Interval, Next: time.Now().Add(time.Duration(q.Interval) * time.Second)}
	case "pause", "resume", "remove":
		if !exists {
			http.NotFound(w, r)
			return
		}
		if q.Action == "pause" {
			v.Paused = true
		} else if q.Action == "resume" {
			v.Paused = false
			v.Next = time.Now()
			v.Failures = 0
		}
	default:
		http.Error(w, "unknown watch action", 400)
		return
	}
	if q.Action == "remove" {
		delete(d.data.Watches, q.ID)
	} else {
		d.data.Watches[q.ID] = v
	}
	if e := d.save(); e != nil {
		if exists {
			d.data.Watches[q.ID] = old
		} else {
			delete(d.data.Watches, q.ID)
		}
		http.Error(w, "could not save watch", 500)
		return
	}
	if (q.Action == "pause" || q.Action == "remove") && d.watchID == q.ID && d.watchCancel != nil {
		d.watchCancel()
	}
	emit(w, v)
}
func (d *daemon) watchLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			d.watchStep(ctx, now)
		}
	}
}
func (d *daemon) watchStep(ctx context.Context, now time.Time) {
	d.mu.Lock()
	var watch SyncWatch
	for _, v := range d.data.Watches {
		if !v.Paused && !now.Before(v.Next) && (watch.ID == "" || v.Next.Before(watch.Next)) {
			watch = v
		}
	}
	if watch.ID == "" || d.watchID != "" {
		d.mu.Unlock()
		return
	}
	requestCtx, cancel := context.WithCancel(ctx)
	d.watchID = watch.ID
	d.watchCancel = cancel
	d.mu.Unlock()
	req, _ := http.NewRequestWithContext(requestCtx, "POST", "http://localhost/v1/sync", nil)
	_, err := d.runSync(req, SyncRequest{Peer: watch.Peer, Grant: watch.Grant, Source: watch.Source, expectedFingerprint: watch.Fingerprint})
	cancelled := requestCtx.Err() != nil
	cancel()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.watchID = ""
	d.watchCancel = nil
	current, ok := d.data.Watches[watch.ID]
	if !ok || current.Paused || current.Next != watch.Next || cancelled {
		return
	}
	end := time.Now()
	delay := time.Duration(watch.Interval) * time.Second
	if err != nil {
		current.Failures++
		current.LastError = err.Error()
		power := current.Failures
		if power > 6 {
			power = 6
		}
		delay *= 1 << power
		if delay > 24*time.Hour {
			delay = 24 * time.Hour
		}
	} else {
		current.Failures = 0
		current.LastError = ""
		current.LastOK = end
	}
	current.Next = end.Add(delay)
	d.data.Watches[watch.ID] = current
	_ = d.save()
}
