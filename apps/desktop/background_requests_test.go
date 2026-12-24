package main

import (
	"testing"
	"time"
)

func TestHideOnCloseRequiresRunningReceiving(t *testing.T) {
	if hideOnClose(false, false, true) || hideOnClose(false, true, false) || hideOnClose(true, true, true) {
		t.Fatal("inactive app should quit on close")
	}
	if !hideOnClose(false, true, true) {
		t.Fatal("active receiving app should hide on close")
	}
}

func TestBackgroundRequestNotificationsDedupeAndCap(t *testing.T) {
	var got []string
	w := &requestWatcher{seen: map[string]struct{}{}, notify: func(_, body string) error { got = append(got, body); return nil }}
	w.hidden.Store(true)
	h := backgroundHome{Listening: struct {
		On bool `json:"on"`
	}{On: true}}
	h.Incoming = append(h.Incoming, struct {
		ID    string `json:"id"`
		Peer  string `json:"peer"`
		State string `json:"state"`
		Files int    `json:"files"`
	}{ID: "one", Peer: "Sam", State: "pending", Files: 3})
	w.process(h)
	w.process(h)
	if len(got) != 1 || got[0] != "Sam wants to send 3 items" {
		t.Fatalf("notifications = %q", got)
	}
	for i := 0; i < 10; i++ {
		w.send(string(rune('a'+i)), "Guest", "wants to send an item")
	}
	if len(got) != 8 {
		t.Fatalf("flood cap allowed %d notifications", len(got))
	}
}

func TestBackgroundWatcherIgnoresVisibleOrUnlisteningRequests(t *testing.T) {
	var count int
	w := &requestWatcher{seen: map[string]struct{}{}, notify: func(string, string) error { count++; return nil }}
	h := backgroundHome{Listening: struct {
		On bool `json:"on"`
	}{On: false}, Pairing: &struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		State    string `json:"state"`
		Incoming bool   `json:"incoming"`
	}{ID: "p", Name: "Sam", State: "compare", Incoming: true}}
	w.process(h)
	if count != 0 {
		t.Fatal("notified while receiving was off")
	}
	h.Listening.On = true
	w.process(h)
	if count != 0 {
		t.Fatal("notified while window was visible")
	}
}

func TestBackgroundWatcherRecoveryBackoffBounds(t *testing.T) {
	delay := time.Second
	for i := 0; i < 8; i++ {
		delay = nextWatchDelay(delay)
		if delay > 30*time.Second {
			t.Fatalf("backoff exceeded cap: %v", delay)
		}
	}
	if delay != 30*time.Second {
		t.Fatalf("test progression = %v", delay)
	}
}
