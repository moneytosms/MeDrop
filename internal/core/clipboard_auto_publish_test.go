package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"deviceshare/internal/clipboard"
)

func TestClipboardAutoPublisherAtomicConsent(t *testing.T) {
	d := new(daemon)
	target := clipboard.AutoTarget{Name: "desk", Fingerprint: strings.Repeat("a", 64)}
	peer := Peer{Name: target.Name, Fingerprint: target.Fingerprint, Permissions: &Permissions{Clipboard: true}}
	d.data.Peers = map[string]Peer{peer.Name: peer}
	d.data.Config.Clipboard = ClipboardSettings{AutoTargetPeer: peer.Name, AutoTargetFingerprint: peer.Fingerprint, MaxPayloadBytes: 64, ExcludedApps: []string{"vault"}}
	t.Cleanup(func() { d.mu.Lock(); defer d.mu.Unlock(); d.clearClipboardOffer() })
	original, err := d.clipboardAutoSnapshot(t.Context())
	if err != nil || original.Policy.Enabled || !original.Eligible || original.Generation == 0 {
		t.Fatal("invalid initial snapshot")
	}
	original.Policy.ExcludedApps[0] = "fixture"
	if d.data.Config.Clipboard.ExcludedApps[0] != "vault" {
		t.Fatal("shared mutable config")
	}
	reject := func(tgt clipboard.AutoTarget, gen uint64, txt string) {
		t.Helper()
		if err := d.publishClipboardAuto(t.Context(), tgt, gen, txt); !errors.Is(err, clipboard.ErrAutoSessionUnavailable) {
			t.Fatalf("unexpected result: %v", err)
		}
	}
	update := func(apply func(*ClipboardSettings)) {
		d.mu.Lock()
		defer d.mu.Unlock()
		before := d.data.Config.Clipboard
		apply(&d.data.Config.Clipboard)
		d.invalidateClipboardAutoLocked(before)
	}
	reject(target, original.Generation, "disabled")
	update(func(c *ClipboardSettings) { c.AutoSync = true })
	cur, _ := d.clipboardAutoSnapshot(t.Context())
	reject(target, original.Generation, "old consent")
	reject(clipboard.AutoTarget{Name: target.Name, Fingerprint: strings.Repeat("b", 64)}, cur.Generation, "wrong pin")
	reject(target, cur.Generation, strings.Repeat("x", 65))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := d.publishClipboardAuto(ctx, target, cur.Generation, "cancelled"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancel ignored")
	}
	if err := d.publishClipboardAuto(t.Context(), target, cur.Generation, "fixture sample"); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	if o := d.clipboardOffer; o == nil || o.pin != target.Fingerprint || o.autoGeneration != cur.Generation || len(d.data.Queue) != 0 {
		d.mu.Unlock()
		t.Fatal("not a pinned ephemeral offer")
	}
	d.mu.Unlock()
	reject(target, cur.Generation, "no replace")
	update(func(c *ClipboardSettings) { c.Paused = true })
	d.mu.Lock()
	hasOffer := d.clipboardOffer != nil
	d.mu.Unlock()
	if hasOffer {
		t.Fatal("paused offer stayed live")
	}
	update(func(c *ClipboardSettings) { c.Paused = false })
	reject(target, cur.Generation, "stale after pause")
	cur, _ = d.clipboardAutoSnapshot(t.Context())
	d.mu.Lock()
	d.armClipboardOfferLocked(&clipboardOffer{id: "manual", expires: time.Now().Add(time.Minute)})
	d.mu.Unlock()
	reject(target, cur.Generation, "manual must survive")
	d.mu.Lock()
	same := d.clipboardOffer != nil && d.clipboardOffer.id == "manual"
	d.clearClipboardOffer()
	peer.Permissions = &Permissions{Clipboard: false}
	d.data.Peers[peer.Name] = peer
	d.mu.Unlock()
	if !same {
		t.Fatal("manual offer replaced")
	}
	reject(target, cur.Generation, "capability removed")
}
