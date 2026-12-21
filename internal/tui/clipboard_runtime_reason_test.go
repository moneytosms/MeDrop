package tui

import (
	"strings"
	"testing"
)

func TestClipboardPolicyExplainsOnlyKnownUnavailableReason(t *testing.T) {
	on, off := true, false
	policy := &clipboardPolicyStatus{
		Enabled: &on, Paused: &off, Eligible: &on, Runtime: "not_implemented",
		RuntimeReason: "source_provenance_unavailable", Peer: "paired",
	}
	m := screen{width: 80, clipboardPolicy: clipboardPolicyViewState{status: policy}}
	rendered := m.clipboardPolicyView()
	if !strings.Contains(rendered, "Native watcher unavailable.") ||
		!strings.Contains(rendered, "This watcher does not read the clipboard.") {
		t.Fatal("missing no-watcher explanation")
	}
	policy.RuntimeReason = "unknown-private-fixture"
	if got := m.clipboardPolicyView(); strings.Contains(got, "unknown-private-fixture") ||
		!strings.Contains(got, "Native watcher unavailable.") {
		t.Fatal("raw reason leaked or old unavailable view changed")
	}
}
