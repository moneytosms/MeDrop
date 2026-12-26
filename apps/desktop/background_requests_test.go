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
	w.rememberReceived(backgroundHome{Received: []backgroundReceived{{TransferKey: "old", Kind: "file", Sender: "Sam"}}})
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

func TestBackgroundWatcherSkipsWhatArrivedWhileOpen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &App{ctx: ctx}
	app.notificationsEnabled.Store(true)
	got := make(chan string, 4)
	w := newRequestWatcher(app)
	w.notify = func(id, _, _ string) { got <- id }
	w.home = func(ctx context.Context, since string, _ bool) (json.RawMessage, error) {
		switch since {
		case "":
			return json.RawMessage(`{"revision":"1","listening":{"on":true},"received":[{"transfer_key":"old","kind":"file"}],"incoming":[{"id":"ask","state":"pending"}]}`), nil
		case "1":
			return json.RawMessage(`{"revision":"2","listening":{"on":true},"received":[{"transfer_key":"new","kind":"file"},{"transfer_key":"old","kind":"file"}]}`), nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	w.setHiddenKnown(true)
	if first, second := <-got, <-got; first != "transfer:ask" || second != "received:new" {
		t.Fatalf("notified %q then %q", first, second)
	}
	w.setHiddenKnown(false)
	if len(got) != 0 {
		t.Fatalf("also notified %q", <-got)
	}
}

func TestClosedWindowStaysHiddenWhenThePageLosesFocus(t *testing.T) {
	old := platformWindowHidden
	platformWindowHidden = func(context.Context) bool { return false }
	t.Cleanup(func() { platformWindowHidden = old })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := &App{ctx: ctx}
	app.background = newRequestWatcher(app)
	app.background.home = func(ctx context.Context, _ string, _ bool) (json.RawMessage, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	app.closeWindow()
	app.SetWindowHidden(false) // blur, from a page that still calls itself visible
	if !app.WindowIsHidden() {
		t.Fatal("a blur event ended the background watcher")
	}
	app.windowShown()
	if app.WindowIsHidden() {
		t.Fatal("the reopened window still counts as hidden")
	}
}

func TestQuitStopsOnlyTheEngineThisAppStarted(t *testing.T) {
	for _, tc := range []struct {
		started, quit bool
		goos          string
		want          bool
	}{
		{true, true, "windows", true}, {true, true, "linux", true}, {true, false, "darwin", true},
		{true, false, "windows", false}, {false, true, "linux", false}, {false, false, "darwin", false},
	} {
		if got := stopEngineOnExit(tc.started, tc.quit, tc.goos); got != tc.want {
			t.Errorf("%+v = %v", tc, got)
		}
	}
}

func TestGuestRequestIsNotifiedWhileNobodyElseCanSend(t *testing.T) {
	const ask = `{"listening":{"on":false},"incoming":[{"id":"one","peer":"Web browser","state":"pending","files":2}]`
	for _, tc := range []struct {
		home string
		want int
	}{
		{ask + `,"guest":{"url":"http://192.0.2.1:9/x","files":[]}}`, 1},
		{ask + `}`, 0}, // no page is open: nothing can arrive
	} {
		var h backgroundHome
		if err := json.Unmarshal([]byte(tc.home), &h); err != nil {
			t.Fatal(err)
		}
		var got []string
		w := &requestWatcher{seen: make(map[string]struct{}), notify: func(_, _, body string) { got = append(got, body) }, app: &App{}}
		w.app.notificationsEnabled.Store(true)
		w.hidden.Store(true)
		w.process(h)
		if len(got) != tc.want || tc.want == 1 && got[0] != "Web browser wants to send 2 items" {
			t.Fatalf("notifications = %q", got)
		}
	}
}
