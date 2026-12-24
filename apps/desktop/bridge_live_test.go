package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run against an explicitly provided daemon built from the same checkout.
// The test creates isolated config and private endpoints and never uses external peers.
func TestLiveDesktopBridge(t *testing.T) {
	daemon := os.Getenv("DEVICE_SHARE_TEST_DAEMON")
	if daemon == "" {
		t.Skip("provide DEVICE_SHARE_TEST_DAEMON to run the two-daemon desktop check")
	}
	start := func(name string) *App {
		t.Helper()
		path := filepath.Join(t.TempDir(), "state")
		reserved, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := reserved.Addr().String()
		reserved.Close()
		cmd := exec.Command(daemon, "--state", path, "--listen", addr, "--name", name)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		a := &App{state: path}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := a.Snapshot(); err == nil {
				return a
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("daemon did not start: %s", name)
		return nil
	}
	left, right := start("left"), start("right")
	type peer struct {
		Name        string
		Address     string
		Fingerprint string
	}
	status := func(a *App) peer {
		t.Helper()
		s, err := a.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var p peer
		if err := json.Unmarshal(s.Status, &p); err != nil {
			t.Fatal(err)
		}
		if p.Fingerprint == "" || p.Address == "" {
			t.Fatalf("unexpected status: %s", s.Status)
		}
		return p
	}
	candidate := status(right)
	fields := url.Values{"v": {"1"}, "name": {candidate.Name}, "addr": {candidate.Address}, "sha256": {candidate.Fingerprint}}
	raw := "deviceshare://pair?" + fields.Encode()
	preview, err := left.PreviewPairCard(raw)
	if err != nil || preview != (PairCardPreview{candidate.Name, candidate.Address, candidate.Fingerprint}) {
		t.Fatalf("canonical preview: %+v: %v", preview, err)
	}
	if _, err := left.PreviewPairCard(raw + "&v=1"); err == nil {
		t.Fatal("duplicate version was accepted")
	}
	if snapshot, err := left.Snapshot(); err != nil || string(snapshot.Peers) != "[]" {
		t.Fatalf("preview must not trust a device: %s: %v", snapshot.Peers, err)
	}
	for _, pair := range []struct{ a, b *App }{{left, right}, {right, left}} {
		p := status(pair.b)
		if err := pair.a.Pair(p.Name, p.Address, p.Fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("exact peer suggestion grant on supporting daemon", func(t *testing.T) {
		if os.Getenv("DEVICE_SHARE_TEST_DISCOVERY_GRANTS") != "1" {
			t.Skip("use a daemon with the peer suggestion grant API")
		}
		pin := status(right).Fingerprint
		grants, err := left.TailscaleGrants()
		if err != nil || len(grants) != 1 || grants[0].Enabled || grants[0].Fingerprint != pin {
			t.Fatalf("initial grant: %+v %v", grants, err)
		}
		if _, err := left.SetTailscaleGrant("right", strings.Repeat("a", 64), true); err == nil {
			t.Fatal("stale pin enabled sharing")
		}
		receipt, err := left.SetTailscaleGrant("right", pin, true)
		if err != nil || !receipt.Enabled || receipt.Fingerprint != pin {
			t.Fatalf("enable: %+v %v", receipt, err)
		}
		grants, err = left.TailscaleGrants()
		if err != nil || len(grants) != 1 || !grants[0].Enabled {
			t.Fatalf("enabled read: %+v %v", grants, err)
		}
		receipt, err = left.SetTailscaleGrant("right", pin, false)
		if err != nil || receipt.Enabled {
			t.Fatalf("disable: %+v %v", receipt, err)
		}
		grants, err = left.TailscaleGrants()
		if err != nil || len(grants) != 1 || grants[0].Enabled {
			t.Fatalf("disabled read: %+v %v", grants, err)
		}
	})
	t.Run("remove exactly one saved clipboard entry via paired daemons", func(t *testing.T) {
		if err := right.request(t.Context(), http.MethodPost, "config", map[string]any{"clipboard": map[string]bool{"history_enabled": true}}, nil); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := right.request(t.Context(), http.MethodPost, "config", map[string]any{"clipboard": map[string]bool{"history_enabled": false}}, nil); err != nil {
				t.Error(err)
			}
		}()
		want, selected := "Keep this example", "Remove this example"
		for _, message := range []string{want, selected} {
			if _, err := left.OfferClipboard("right", status(right).Fingerprint, message); err != nil {
				t.Fatal(err)
			}
			if got, err := right.PullClipboardPreview("left", status(left).Fingerprint); err != nil || got.Text != message {
				t.Fatalf("explicit pull failed: %v", err)
			}
		}
		view, err := right.ClipboardHistory()
		if err != nil || len(view.Entries) != 2 {
			t.Fatalf("expected two saved entries: %v", err)
		}
		var key string
		for _, entry := range view.Entries {
			if entry.Preview == selected {
				key = entry.RemovalKey
			}
		}
		if key == "" {
			t.Fatal("selected entry not found")
		}
		if result, err := right.removeClipboardHistoryEntry(t.Context(), key, func() (bool, error) { return false, nil }); err != nil || result.Removed {
			t.Fatalf("declined removal returned a mutation: %v", err)
		}
		if result, err := right.removeClipboardHistoryEntry(t.Context(), key, func() (bool, error) { return true, nil }); err != nil || !result.Removed {
			t.Fatalf("selected removal failed: %v", err)
		}
		remaining, err := right.ClipboardHistory()
		if err != nil || !remaining.Enabled || len(remaining.Entries) != 1 || remaining.Entries[0].Preview != want {
			t.Fatalf("removal did not preserve the other entry and setting: %v", err)
		}
		owner, err := left.ClipboardHistory()
		if err != nil || owner.Enabled || len(owner.Entries) != 0 {
			t.Fatalf("receiver removal changed sender history: %v", err)
		}
	})
	t.Run("verified PNG via paired daemons", func(t *testing.T) {
		var payload bytes.Buffer
		if err := png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
			t.Fatal(err)
		}
		before, err := right.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		pin := status(left).Fingerprint
		source := filepath.Join(t.TempDir(), "offer.png")
		if err := os.WriteFile(source, payload.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		receipt, err := left.offerClipboardPNG(t.Context(), "right", status(right).Fingerprint,
			func() (string, error) { return source, nil }, func(path string, size int64) (bool, error) {
				return path == source && size == int64(payload.Len()), nil
			})
		if err != nil || receipt == nil {
			t.Fatalf("explicit offer through real daemon failed: %v", err)
		}
		if result, err := right.saveClipboardPNG(t.Context(), "left", pin, func() (string, error) { return "", nil }); err != nil || result.Saved {
			t.Fatal("cancel did not leave the offer available")
		}
		target := filepath.Join(t.TempDir(), "fixture.png")
		if result, err := right.saveClipboardPNG(t.Context(), "left", pin, func() (string, error) { return target, nil }); err != nil || !result.Saved {
			t.Fatalf("failed to save through real daemon: %v", err)
		}
		got, err := os.ReadFile(target)
		if err != nil || !bytes.Equal(got, payload.Bytes()) {
			t.Fatal("saved PNG bytes differ")
		}
		if result, err := right.saveClipboardPNG(t.Context(), "left", pin, func() (string, error) { return target + ".again", nil }); err == nil || result.Saved {
			t.Fatal("already-consumed offer was saved again")
		}
		if _, err := left.offerClipboardPNG(t.Context(), "right", status(right).Fingerprint, func() (string, error) { return source, nil }, func(string, int64) (bool, error) { return true, nil }); err != nil {
			t.Fatal(err)
		}
		review, err := right.reviewClipboardPNG(t.Context(), "left", pin)
		if err != nil || review.Width != 2 || review.Height != 1 || review.Size != payload.Len() {
			t.Fatalf("real PNG metadata review: %+v %v", review, err)
		}
		reviewedTarget := filepath.Join(t.TempDir(), "reviewed.png")
		if _, err := os.Lstat(reviewedTarget); !os.IsNotExist(err) {
			t.Fatal("review wrote a file")
		}
		if ok, err := right.saveReviewedClipboardPNG(t.Context(), review.Key, func() (string, error) { return reviewedTarget, nil }); err != nil || !ok {
			t.Fatalf("real reviewed save: %v %v", ok, err)
		}
		saved, err := os.ReadFile(reviewedTarget)
		if err != nil || !bytes.Equal(saved, payload.Bytes()) {
			t.Fatal("reviewed file bytes differ")
		}
		after, err := right.Snapshot()
		if err != nil || !bytes.Equal(before.Inbox, after.Inbox) || !bytes.Equal(before.Queue, after.Queue) {
			t.Fatal("direct PNG save changed inbox or queue")
		}
	})
	note := "desktop bridge e2e — received exactly"
	livePin := status(right).Fingerprint
	stalePin := strings.Repeat("0", 64)
	before, err := left.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := left.Send("right", stalePin, nil, note); err == nil {
		t.Fatal("stale pin accepted an explicit text send")
	}
	if err := left.SendClipboard("right", stalePin, note); err == nil {
		t.Fatal("stale pin accepted an explicit clipboard send")
	}
	after, err := left.Snapshot()
	if err != nil || string(before.Queue) != string(after.Queue) {
		t.Fatalf("stale sends changed queue: %s -> %s, %v", before.Queue, after.Queue, err)
	}
	if _, err := left.StartDraftClipboardForwarding("right", livePin); err == nil {
		t.Fatal("draft auto source enabled by default")
	}
	if result, err := left.reviewDraftClipboardPolicy("enable-target", "right", livePin, func(review draftPolicyReview) (bool, error) {
		if review.CurrentPeer != "" || review.RequestedPin != livePin || !strings.Contains(review.CurrentMode, "disabled") {
			t.Fatal("wrong live review before policy setup")
		}
		return false, nil
	}); err != nil || result.State != "cancelled" {
		t.Fatal("declined native review changed policy", err)
	}
	if _, err := left.StartDraftClipboardForwarding("right", livePin); err == nil {
		t.Fatal("cancelled review started source")
	}
	// Another local client edits the saved policy while the native dialog is
	// open. The reviewed transaction must reject the stale revision.
	if _, err := left.reviewDraftClipboardPolicy("enable-target", "right", livePin, func(review draftPolicyReview) (bool, error) {
		return true, left.request(t.Context(), http.MethodPost, "config", map[string]any{"clipboard": map[string]int{"max_payload_bytes": 2048}}, nil)
	}); err == nil {
		t.Fatal("stale native review enabled source")
	}
	if _, err := left.StartDraftClipboardForwarding("right", livePin); err == nil {
		t.Fatal("stale review started source")
	}
	if result, err := left.reviewDraftClipboardPolicy("enable-target", "right", livePin, func(review draftPolicyReview) (bool, error) {
		if review.CurrentPeer != "" {
			t.Fatal("unexpected target after stale review")
		}
		return review.RequestedPeer == "right" && review.RequestedPin == livePin, nil
	}); err != nil || result.State != "enabled" {
		t.Fatal("live reviewed policy enable failed", err)
	}
	if _, err := left.StartDraftClipboardForwarding("right", stalePin); err == nil {
		t.Fatal("stale draft target accepted")
	}
	session, err := left.StartDraftClipboardForwarding("right", livePin)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := left.OfferCopiedDraft(session, "token=synthetic"); err != nil || result.State != "skipped" {
		t.Fatal("source did not filter recognizable secret", err)
	}
	if result, err := left.OfferCopiedDraft(session, note); err != nil || result.State != "offered" {
		t.Fatal("draft source offer failed", err)
	}
	if got, err := right.PullClipboardPreview("left", status(left).Fingerprint); err != nil || got.Text != note {
		t.Fatal("draft source exact bytes not retrieved", err)
	}
	if _, err := right.PullClipboardPreview("left", status(left).Fingerprint); err == nil {
		t.Fatal("draft source offer was replayable")
	}
	snapshot, err := left.Snapshot()
	if err != nil || string(snapshot.Queue) != "[]" {
		t.Fatal("draft source wrote transfer queue")
	}
	t.Run("scoped application inbox delivery through native bridges", func(t *testing.T) {
		senderPin := status(left).Fingerprint
		if v, err := right.SourceInboxStatus(); err != nil || *v.Enabled || v.Current != nil {
			t.Fatal("receiver default not off", err)
		}
		if result, err := right.reviewSourceInbox("enable", "left", senderPin, "", func(review sourceInboxReview) (bool, error) {
			if review.Peer != "left" || review.Pin != senderPin {
				t.Fatal("wrong receiver review")
			}
			return false, nil
		}); err != nil || result.State != "cancelled" || *result.Status.Enabled {
			t.Fatal("declined inbox consent changed receiver", err)
		}
		left.StopDraftClipboardForwarding(session)
		if id, err := left.startReviewedDraftDelivery("right", livePin, func() (bool, error) { return false, nil }); err != nil || id != "" {
			t.Fatal("declined delivery started source", err)
		}
		if result, err := right.reviewSourceInbox("enable", "left", senderPin, "", func(review sourceInboxReview) (bool, error) {
			return review.Pin == senderPin && review.Action == "enable", nil
		}); err != nil || result.State != "enabled" || !*result.Status.Enabled {
			t.Fatal("exact receive consent not enabled", err)
		}
		delivery, err := left.startReviewedDraftDelivery("right", livePin, func() (bool, error) { return true, nil })
		if err != nil || delivery == "" {
			t.Fatal("explicit delivery not started", err)
		}
		time.Sleep(550 * time.Millisecond)
		const literal = "<b>app source literal</b>\nsecond line"
		if result, err := left.OfferCopiedDraft(delivery, literal); err != nil || result.State != "offered" || result.AutoDelivery != "received" {
			t.Fatal("app inbox delivery not confirmed", err)
		}
		v, err := right.SourceInboxStatus()
		if err != nil || v.Current == nil {
			t.Fatal("missing source metadata", err)
		}
		current := v.Current
		preview, err := right.ReadSourceInbox("left", senderPin, current.Generation)
		if err != nil || preview.Text != literal || preview.Digest != current.Digest {
			t.Fatal("wrong literal preview", err)
		}
		writes := 0
		fakeWriter := func(value string) error {
			writes++
			if value != literal {
				t.Fatal("wrong verified clipboard bytes")
			}
			return nil
		}
		if err := right.copySourceInboxReviewed("left", senderPin, current.Generation, strings.Repeat("a", 64), fakeWriter); err == nil || writes != 0 {
			t.Fatal("wrong digest reached clipboard writer")
		}
		if err := right.copySourceInboxReviewed("left", senderPin, current.Generation, current.Digest, fakeWriter); err != nil || writes != 1 {
			t.Fatal("explicit exact copy failed", err)
		}
		if result, err := right.reviewSourceInbox("clear", "left", senderPin, current.Generation, func(review sourceInboxReview) (bool, error) { return false, nil }); err != nil || result.State != "cancelled" || result.Status.Current == nil {
			t.Fatal("declined clear changed volatile item", err)
		}
		time.Sleep(550 * time.Millisecond)
		if result, err := left.OfferCopiedDraft(delivery, "new source fixture"); err != nil || result.AutoDelivery != "received" {
			t.Fatal("new source receipt unavailable", err)
		}
		if _, err := right.ReadSourceInbox("left", senderPin, current.Generation); err == nil {
			t.Fatal("stale preview returned replacement")
		}
		if err := right.copySourceInboxReviewed("left", senderPin, current.Generation, current.Digest, fakeWriter); err == nil || writes != 1 {
			t.Fatal("stale reviewed copy wrote replacement")
		}
		v, err = right.SourceInboxStatus()
		if err != nil || v.Current == nil || v.Current.Generation == current.Generation {
			t.Fatal("latest source item not advanced", err)
		}
		if result, err := right.reviewSourceInbox("clear", "left", senderPin, v.Current.Generation, func(review sourceInboxReview) (bool, error) { return review.Generation == v.Current.Generation, nil }); err != nil || result.State != "cleared" || result.Status.Current != nil {
			t.Fatal("exact source clear failed", err)
		}
		if result, err := right.reviewSourceInbox("pause", "left", senderPin, "", func(review sourceInboxReview) (bool, error) { return true, nil }); err != nil || result.State != "paused" || *result.Status.Enabled {
			t.Fatal("source pause failed", err)
		}
		time.Sleep(550 * time.Millisecond)
		if result, err := left.OfferCopiedDraft(delivery, "manual fallback fixture"); err != nil || result.AutoDelivery != "not_confirmed" {
			t.Fatal("paused recipient incorrectly confirmed delivery", err)
		}
		if got, err := right.PullClipboardPreview("left", senderPin); err != nil || got.Text != "manual fallback fixture" {
			t.Fatal("manual fallback unavailable", err)
		}
		left.StopDraftClipboardForwarding(delivery)
		if _, err := left.OfferCopiedDraft(delivery, "stopped delivery"); err == nil {
			t.Fatal("stale session delivered after stop")
		}
	})
	if result, err := left.reviewDraftClipboardPolicy("pause-target", "right", livePin, func(review draftPolicyReview) (bool, error) {
		return review.CurrentPeer == "right" && review.CurrentPin == livePin && strings.Contains(review.CurrentMode, "enabled"), nil
	}); err != nil || result.State != "paused" {
		t.Fatal("live reviewed pause failed", err)
	}
	if _, err := left.StartDraftClipboardForwarding("right", livePin); err == nil {
		t.Fatal("paused policy started new source")
	}
	left.StopDraftClipboardForwarding(session)
	if _, err := left.OfferCopiedDraft(session, "after stop"); err == nil {
		t.Fatal("stopped draft source accepted input")
	}
	// Explicit manual sends still use the transfer queue and preserve the
	// existing inbox export and discard assertions below.
	if err := left.SendClipboard("right", livePin, note); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		s, err := right.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		var items []struct {
			Path string
			Kind string
		}
		if err := json.Unmarshal(s.Inbox, &items); err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if strings.EqualFold(item.Kind, "clipboard") {
				got, err := right.InboxText(item.Path)
				if err != nil || got != note {
					t.Fatal(fmt.Errorf("inbox copy mismatch: %q: %v", got, err))
				}
				record, err := right.exportRecord(item.Path)
				if err != nil {
					t.Fatal(err)
				}
				saved := filepath.Join(t.TempDir(), "saved.txt")
				if err := right.exportInbox(record, saved); err != nil {
					t.Fatal(err)
				}
				if bytes, err := os.ReadFile(saved); err != nil || string(bytes) != note {
					t.Fatalf("export changed bytes: %v", err)
				}

				s, err := left.Snapshot()
				if err != nil {
					t.Fatal(err)
				}
				var jobs []struct{ ID, Status string }
				if err := json.Unmarshal(s.Queue, &jobs); err != nil {
					t.Fatal(err)
				}
				if len(jobs) != 1 {
					t.Fatalf("unexpected clipboard queue: %s", s.Queue)
				}
				for ; ; time.Sleep(25 * time.Millisecond) {
					if err := left.QueueAction(jobs[0].ID, "discard"); err == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("completed clipboard job could not be discarded")
					}
				}
				if after, err := right.InboxText(item.Path); err != nil || after != note {
					t.Fatalf("discard touched receiver: %q %v", after, err)
				}
				if err := left.Send("right", livePin, nil, note); err != nil {
					t.Fatal(err)
				}
				if err := left.SendClipboard("right", livePin, note); err != nil {
					t.Fatal(err)
				}
				if err := left.Revoke("right", livePin); err != nil {
					t.Fatal(err)
				}
				if err := left.Send("right", livePin, nil, note); err == nil {
					t.Fatal("revoked peer accepted a send")
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	s, _ := left.Snapshot()
	t.Fatalf("message did not arrive; sender queue=%s", s.Queue)
}

func TestLiveExplicitLaunch(t *testing.T) {
	daemon := os.Getenv("DEVICE_SHARE_TEST_DAEMON")
	if daemon == "" {
		t.Skip("provide DEVICE_SHARE_TEST_DAEMON for the real launch check")
	}
	a := &App{state: filepath.Join(t.TempDir(), "state")}
	if a.CanStartDaemon() || a.StartLocalDaemon() == nil {
		t.Fatal("launcher silently found a daemon")
	}
	a.daemon = daemon
	if !a.CanStartDaemon() {
		t.Fatal("explicitly configured daemon is unavailable")
	}
	if err := a.StartLocalDaemon(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.request(context.Background(), "POST", "stop", map[string]string{}, nil) })
	data, err := a.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var status struct{ Address string }
	if err := json.Unmarshal(data.Status, &status); err != nil {
		t.Fatal(err)
	}
	ip, _, err := net.SplitHostPort(status.Address)
	if err != nil || !net.ParseIP(ip).IsLoopback() {
		t.Fatalf("launcher opened a non-loopback address: %q", status.Address)
	}
}
