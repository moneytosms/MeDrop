package tui

import (
	"strings"
	"testing"
)

func TestQueueProgressStates(t *testing.T) {
	rate, eta := float64(2048), 2.2
	p := &queueProgress{Phase: "streaming", TotalBytes: 100, StreamedBytes: 100,
		AcknowledgedBytes: 0, BytesPerSecond: &rate, ETASeconds: &eta}
	rows := strings.Join(progressLines(p), "\n")
	for _, part := range []string{"Streamed: 100/100 B", "Peer receipts: 0 B", "2.0 KiB/s", "~3s"} {
		if !strings.Contains(rows, part) {
			t.Errorf("missing %q from %q", part, rows)
		}
	}
	if strings.Contains(rows, "%") || strings.Contains(rows, "complete") {
		t.Fatalf("tentative streaming displayed as completion: %q", rows)
	}
	p.Phase = "awaiting_receipt"
	if got := strings.Join(progressLines(p), "\n"); got != "Waiting for peer receipt" {
		t.Errorf("unexpected awaiting receipt text: %q", got)
	}
	if progressLines(nil) != nil {
		t.Fatal("old daemon must not show fabricated progress")
	}
}

func TestQueueRefreshPreservesSelectionAndIgnoresStaleResponses(t *testing.T) {
	m := screen{mode: "queue", title: "queue", request: 5, page: 1,
		choices: []choice{{Value: "a"}, {Value: "b"}}}
	model, tick := m.Update(selection{id: 5, mode: m.mode, choices: []choice{{Value: "b"}, {Value: "a"}}})
	got := model.(screen)
	if tick == nil || got.choices[got.page].Value != "b" {
		t.Fatalf("refresh changed selected transfer: %+v", got)
	}
	got.mode, got.request = "devices", 6
	model, tick = got.Update(selection{id: 5, mode: "queue", choices: []choice{{Value: "c"}}})
	if tick != nil || model.(screen).choices[0].Value != "b" {
		t.Fatal("stale queue result refreshed a different screen")
	}
	if _, tick = got.Update(queueTick{5}); tick != nil {
		t.Fatal("stale queue timer started a request")
	}
}
