package bindings

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/client"
)

func TestAndroidScopedSourceInboxPaired(t *testing.T) {
	sender := Start(t.TempDir(), "127.0.0.1:0", "sender")
	defer sender.Stop()
	receiver := Start(t.TempDir(), "127.0.0.1:0", "android")
	defer receiver.Stop()
	a, b := awaitStatus(t, sender), awaitStatus(t, receiver)
	for _, v := range []struct {
		s *Session
		p map[string]string
	}{{sender, b}, {receiver, a}} {
		raw, _ := json.Marshal(map[string]any{"name": v.p["name"], "address": v.p["address"], "fingerprint": v.p["fingerprint"], "permissions": map[string]bool{"clipboard": true}})
		if _, e := v.s.Call("POST", "peers", string(raw)); e != nil {
			t.Fatal(e)
		}
	}
	current, e := receiver.InspectSourceInbox()
	if e != nil || *current.status.Enabled || current.status.Current != nil {
		t.Fatal("enabled by default", e)
	}
	if _, e = receiver.EnableSourceInbox("sender", strings.Repeat("a", 64)); e == nil {
		t.Fatal("wrong pin enabled")
	}
	enabled, e := receiver.EnableSourceInbox("sender", a["fingerprint"])
	if e != nil || !*enabled.status.Enabled {
		t.Fatal("enable failed", e)
	}
	// The sender uses the shared explicit application source route, never any OS clipboard.
	call := func(route string, body any) []byte {
		t.Helper()
		raw, e := client.Call(sender.ctx, sender.state, "POST", route, body)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	call("clipboard/auto", map[string]string{"action": "select", "peer": "android", "fingerprint": b["fingerprint"]})
	call("config", map[string]any{"clipboard": map[string]bool{"auto_sync": true}})
	call("clipboard/auto", map[string]string{"action": "resume"})
	offer := func(text string) {
		t.Helper()
		raw := call("clipboard/auto/source", map[string]string{"action": "prepare-deliver", "peer": "android", "fingerprint": b["fingerprint"]})
		var ticket struct{ Ticket string }
		if json.Unmarshal(raw, &ticket) != nil || len(ticket.Ticket) != 64 {
			t.Fatal("prepare failed")
		}
		raw = call("clipboard/auto/source", map[string]string{"action": "offer", "ticket": ticket.Ticket, "text": text})
		var receipt struct {
			AutoDelivery string `json:"auto_delivery"`
		}
		if json.Unmarshal(raw, &receipt) != nil || receipt.AutoDelivery != "received" {
			t.Fatal("source delivery not confirmed", string(raw))
		}
	}
	offer("literal source one")
	old, e := receiver.InspectSourceInbox()
	if e != nil || old.status.Current == nil {
		t.Fatal("missing volatile item", e)
	}
	time.Sleep(600 * time.Millisecond)
	offer("literal source two")
	if _, e = receiver.ClearSourceInbox(old, old.status.Current.Generation, old.status.Current.Digest); e == nil {
		t.Fatal("stale generation cleared new item")
	}
	latest, e := receiver.InspectSourceInbox()
	if e != nil || latest.status.Current == nil {
		t.Fatal("new generation missing", e)
	}
	if _, e = receiver.ReadSourceInboxPreview(latest, latest.status.Current.Generation, strings.Repeat("a", 64)); e == nil {
		t.Fatal("wrong digest read")
	}
	text, e := receiver.ReadSourceInboxPreview(latest, latest.status.Current.Generation, latest.status.Current.Digest)
	if e != nil || text != "literal source two" {
		t.Fatal("exact read failed", e)
	}
	if _, e = receiver.ReadSourceInboxPreview(latest, latest.status.Current.Generation, latest.status.Current.Digest); e == nil {
		t.Fatal("review replayed")
	}
	latest, e = receiver.InspectSourceInbox()
	if e != nil || latest.status.Current == nil {
		t.Fatal("current metadata unavailable", e)
	}
	cleared, e := receiver.ClearSourceInbox(latest, latest.status.Current.Generation, latest.status.Current.Digest)
	if e != nil || cleared.status.Current != nil {
		t.Fatal("clear failed", e)
	}
	paused, e := receiver.PauseSourceInbox(cleared, "sender", a["fingerprint"])
	if e != nil || *paused.status.Enabled || paused.status.Current != nil {
		t.Fatal("pause failed", e)
	}
	history, e := client.Call(receiver.ctx, receiver.state, "GET", "clipboard/history", nil)
	if e != nil || !strings.Contains(string(history), `"entries":[]`) {
		t.Fatal("source leaked history", e, history)
	}
}
