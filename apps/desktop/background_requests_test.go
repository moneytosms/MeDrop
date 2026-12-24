package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestHideOnCloseRequiresRunningReceiving(t *testing.T) {
	if hideOnClose(true, true, true) || hideOnClose(false, false, true) || hideOnClose(false, true, false) {
		t.Fatal("inactive app or explicit quit should exit")
	}
	if !hideOnClose(false, true, true) {
		t.Fatal("active receiving app should hide on close")
	}
}

func TestBackgroundRequestNotificationsDedupeAndCap(t *testing.T) {
	var got []string
	w := &requestWatcher{seen: make(map[string]struct{}), notify: func(_, title, body string) { got = append(got, title+" "+body) }}
	w.app = &App{}
	w.app.notificationsEnabled.Store(true)
	w.hidden.Store(true)
	h := backgroundHome{Listening: backgroundListening{On: true}, Incoming: []backgroundIncoming{{ID: "one", Peer: "Sam", State: "pending", Files: 3}}}
	w.process(h)
	w.process(h)
	if len(got) != 1 || got[0] != "MeDrop Sam wants to send 3 items" {
		t.Fatalf("notifications = %q", got)
	}
	for i := 0; i < 12; i++ {
		w.send(string(rune('a'+i)), "Guest", "wants to send an item")
	}
	if len(got) != requestNotificationCap {
		t.Fatalf("flood cap allowed %d notifications", len(got))
	}
}

func TestBackgroundNotificationsCoverPairingAndReceivedWithoutNames(t *testing.T) {
	var got []string
	w := &requestWatcher{seen: make(map[string]struct{}), notify: func(_, title, body string) { got = append(got, title+" "+body) }}
	w.app = &App{}
	w.app.notificationsEnabled.Store(true)
	w.hidden.Store(true)
	h := backgroundHome{
		Listening: backgroundListening{On: true},
		Pairing:   &backgroundPairing{ID: "pair", Name: "Sam", State: "compare", Incoming: true},
		Received:  []backgroundReceived{{TransferKey: "rx", Kind: "file", Sender: "Sam"}, {TransferKey: "rx", Kind: "file", Sender: "Sam"}},
	}
	w.observeVisible(backgroundHome{Received: []backgroundReceived{{TransferKey: "old", Kind: "file", Sender: "Sam"}}})
	w.process(h)
	if len(got) != 2 || got[0] != "MeDrop Sam wants to connect" || got[1] != "MeDrop Sam sent you 2 files" {
		t.Fatalf("initial notifications = %q", got)
	}
	h.Pairing = nil
	w.process(h)
	w.process(h)
	if len(got) != 2 {
		t.Fatalf("received notifications = %q", got)
	}
}

func TestVisibleNotificationIsNotRepeatedByBackgroundWatcher(t *testing.T) {
	var count int
	w := &requestWatcher{seen: make(map[string]struct{}), notify: func(string, string, string) { count++ }}
	w.app = &App{}
	w.app.notificationsEnabled.Store(true)
	w.hidden.Store(true)
	w.remember("transfer:one") // the visible page owned this notification
	w.process(backgroundHome{Listening: backgroundListening{On: true}, Incoming: []backgroundIncoming{{ID: "one", Peer: "Sam", State: "pending"}}})
	if count != 0 {
		t.Fatalf("watcher repeated the page notification %d times", count)
	}
}

func TestBackgroundWatcherDoesNotNotifyWhenVisibleOrDisabled(t *testing.T) {
	var count int
	w := &requestWatcher{seen: make(map[string]struct{}), notify: func(string, string, string) { count++ }}
	w.app = &App{}
	h := backgroundHome{Listening: backgroundListening{On: true}, Incoming: []backgroundIncoming{{ID: "one", Peer: "Sam", State: "pending"}}}
	w.process(h)
	w.hidden.Store(true)
	w.process(h) // notification switch defaults off
	w.app.notificationsEnabled.Store(true)
	w.process(h)
	if count != 1 {
		t.Fatalf("enabling notifications while hidden produced %d notifications", count)
	}
	w.hidden.Store(false)
	h.Incoming = []backgroundIncoming{{ID: "two", Peer: "Sam", State: "pending"}}
	w.process(h)
	if count != 1 {
		t.Fatalf("notifications = %d", count)
	}
}

func TestBackgroundWatcherSeenIsBounded(t *testing.T) {
	w := &requestWatcher{seen: make(map[string]struct{})}
	for i := 0; i < requestSeenCap+40; i++ {
		w.remember(string(rune(i + 1)))
	}
	if len(w.seen) != requestSeenCap || len(w.seenOrder) != requestSeenCap {
		t.Fatalf("seen state grew to %d/%d", len(w.seen), len(w.seenOrder))
	}
}

func TestBackgroundWatcherBackoffIsCapped(t *testing.T) {
	delay := time.Second
	for i := 0; i < 8; i++ {
		delay = nextWatchDelay(delay)
		if delay > 30*time.Second {
			t.Fatalf("backoff exceeded cap: %v", delay)
		}
	}
	if delay != 30*time.Second {
		t.Fatalf("backoff ended at %v", delay)
	}
}

func TestBackgroundWatcherStopsWhenVisibleOrAppEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &App{ctx: ctx}
	started := make(chan struct{}, 2)
	stopped := make(chan struct{}, 2)
	w := newRequestWatcher(app)
	w.home = func(ctx context.Context, _ string, _ bool) (json.RawMessage, error) {
		started <- struct{}{}
		<-ctx.Done()
		stopped <- struct{}{}
		return nil, ctx.Err()
	}
	w.setHiddenKnown(true)
	<-started
	w.setHiddenKnown(false)
	<-stopped
	if w.hidden.Load() || !w.consumeResume() {
		t.Fatal("visible transition did not stop and mark the watcher")
	}
	w.setHiddenKnown(true)
	<-started
	cancel()
	<-stopped
}
