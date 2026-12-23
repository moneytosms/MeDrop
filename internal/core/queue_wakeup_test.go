package core

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQueueWakeBroadcastAndGeneration(t *testing.T) {
	var d daemon
	d.mu.Lock()
	first, second := d.queueWakeLocked(), d.queueWakeLocked()
	if first != second {
		t.Fatal("lanes did not share one wake generation")
	}
	d.signalQueueLocked()
	d.signalQueueLocked() // Repeated changes with no waiters must not block.
	third := d.queueWakeLocked()
	d.mu.Unlock()

	for _, wake := range []<-chan struct{}{first, second} {
		select {
		case <-wake:
		default:
			t.Fatal("changed queue lost a notification before select")
		}
	}
	select {
	case <-third:
		t.Fatal("new generation inherited an old notification")
	default:
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if waitQueueChange(ctx, third, time.Time{}) {
		t.Fatal("idle queue worker ignored cancellation")
	}
	// A timer that has already become due must return even without a signal.
	if !waitQueueChange(context.Background(), third, time.Now().Add(-time.Second)) {
		t.Fatal("due timer failed to wake")
	}
}

func TestQueueDeadlineIgnoresBlockedPinsAndUnusedAuxLane(t *testing.T) {
	now := time.Now()
	expiry, overdue := now.Add(9*time.Second), now.Add(-time.Second)
	d := daemon{jobCancels: map[string]context.CancelFunc{}}
	d.data.Queue = []Job{
		{ID: "active", Status: "paused", TargetFingerprint: "pin-A"},
		{ID: "blocked", Status: "queued", TargetFingerprint: "pin-A", Kind: "text", Files: []File{{Size: 1}}, Next: now.Add(2 * time.Second)},
		{ID: "bulk", Status: "queued", TargetFingerprint: "pin-B", Kind: "file", Next: now.Add(3 * time.Second)},
		{ID: "small", Status: "queued", TargetFingerprint: "pin-C", Kind: "text", Files: []File{{Size: 1}}, Next: now.Add(5 * time.Second)},
		{ID: "paused", Status: "paused", TargetFingerprint: "pin-D", Expires: &expiry},
	}
	if got := d.nextQueueDeadlineLocked(now, true); !got.Equal(expiry) {
		t.Fatalf("idle auxiliary lane should only check expiry: %v", got)
	}
	d.jobCancels["active"] = func() {}
	if got := d.nextQueueDeadlineLocked(now, false); !got.Equal(now.Add(3 * time.Second)) {
		t.Fatalf("general lane scheduled a blocked pin: %v", got)
	}
	if got := d.nextQueueDeadlineLocked(now, true); !got.Equal(now.Add(5 * time.Second)) {
		t.Fatalf("auxiliary lane chose a non-message deadline: %v", got)
	}
	d.data.Queue = append(d.data.Queue, Job{ID: "expired-uncommitted", Status: "paused", Expires: &overdue})
	if got := d.nextQueueDeadlineLocked(now, false); !got.Equal(now.Add(queueExpiryRetry)) {
		t.Fatalf("expiry failure not backed off: %v", got)
	}
	// An already-due job blocked by an active pin cannot cause timer spin;
	// the reservation-release broadcast will make it selectable.
	d.data.Queue = d.data.Queue[:2]
	d.data.Queue[1].Next = now.Add(-time.Second)
	if got := d.nextQueueDeadlineLocked(now, false); !got.IsZero() {
		t.Fatalf("blocked ready work should wait for a signal: %v", got)
	}
	delete(d.jobCancels, "active")
	if got := d.nextQueueJobLocked(now, false); got != 1 {
		t.Fatalf("released pin is no longer selectable: %d", got)
	}
}

// Exercise actual local enqueue, timer expiry, cancellation, manual retry and
// the real peer's verified output. No timing threshold depends on CPU load.
func TestQueueWakeIdleAndBackoffRealDaemon(t *testing.T) {
	sender, receiver := startDaemonPair(t)
	// An isolated TCP listener immediately closes each connection, inducing
	// a deterministic failed TLS attempt without contacting another service.
	// Restore the already verified receiver endpoint after failure.
	reject, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			conn, err := reject.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = reject.Close(); <-stopped })
	bad := receiver.status
	bad.Address = reject.Addr().String()
	post(t, sender, "/v1/peers", bad, 200)
	var job Job
	decodeJob(t, post(t, sender, "/v1/send", map[string]any{"peer": receiver.status.Name, "kind": "text", "text": "timer fixture"}, 202), &job)
	waitQueueState(t, sender, job.ID, func(j Job) bool { return j.Status == "queued" && j.Attempts == 1 })
	post(t, sender, "/v1/peers", receiver.status, 200)
	// No explicit resume/retry: the stored next retry deadline must fire.
	waitQueueState(t, sender, job.ID, func(j Job) bool { return j.Status == "complete" })
	verifyTextInbox(t, receiver, "timer fixture")

	post(t, sender, "/v1/peers", bad, 200)
	var waiting Job
	decodeJob(t, post(t, sender, "/v1/send", map[string]any{"peer": receiver.status.Name, "kind": "text", "text": "resumed fixture"}, 202), &waiting)
	waitQueueState(t, sender, waiting.ID, func(j Job) bool { return j.Status == "queued" && j.Attempts == 1 })
	post(t, sender, "/v1/queue", map[string]string{"id": waiting.ID, "action": "pause"}, 200)
	post(t, sender, "/v1/peers", receiver.status, 200)
	post(t, sender, "/v1/queue", map[string]string{"id": waiting.ID, "action": "cancel"}, 200)
	waitQueueState(t, sender, waiting.ID, func(j Job) bool { return j.Status == "cancelled" })
	post(t, sender, "/v1/queue", map[string]string{"id": waiting.ID, "action": "retry"}, 200)
	waitQueueState(t, sender, waiting.ID, func(j Job) bool { return j.Status == "complete" })
	verifyTextInbox(t, receiver, "resumed fixture")
}

func decodeJob(t *testing.T, raw []byte, job *Job) {
	t.Helper()
	if err := json.Unmarshal(raw, job); err != nil || job.ID == "" {
		t.Fatalf("invalid queue response: %s", raw)
	}
}

func waitQueueState(t *testing.T, sender *testDaemon, id string, matches func(Job) bool) Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, raw := callControl(sender, http.MethodGet, "/v1/queue", nil)
		var jobs []Job
		if code != 200 || json.Unmarshal(raw, &jobs) != nil {
			t.Fatalf("invalid queue: %d %s", code, raw)
		}
		for _, job := range jobs {
			if job.ID == id && matches(job) {
				return job
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected queue state did not arrive: %v", jobs)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func verifyTextInbox(t *testing.T, receiver *testDaemon, want string) {
	t.Helper()
	code, raw := callControl(receiver, http.MethodGet, "/v1/inbox", nil)
	var inbox []Item
	if code != 200 || json.Unmarshal(raw, &inbox) != nil {
		t.Fatalf("invalid inbox: %d %s", code, raw)
	}
	for _, item := range inbox {
		p := item.Path
		if !filepath.IsAbs(p) {
			p = filepath.Join(receiver.dir, p)
		}
		if data, err := os.ReadFile(p); err == nil && string(data) == want {
			return
		}
	}
	t.Fatalf("expected exact received text %q", want)
}

// Verify the generation stays open on a failed persistence attempt and closes
// after an accepted enqueue; inspect the durable store independently.
func TestQueueWakeOnlyAfterDurableEnqueue(t *testing.T) {
	fp := strings.Repeat("a", 64)
	p := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(p, []byte("wake fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	d := &daemon{dir: filepath.Join(t.TempDir(), "missing"), data: db{Peers: map[string]Peer{
		"peer": {Name: "peer", Fingerprint: fp, Address: "127.0.0.1:12345"},
	}}}
	d.mu.Lock()
	wake := d.queueWakeLocked()
	d.mu.Unlock()
	raw, _ := json.Marshal(map[string]any{"peer": "peer", "target_fingerprint": fp, "paths": []string{p}})
	call := func() int {
		w := httptest.NewRecorder()
		d.control(w, httptest.NewRequest("POST", "/v1/send", strings.NewReader(string(raw))), Peer{})
		return w.Code
	}
	if got := call(); got != 500 || len(d.data.Queue) != 0 {
		t.Fatalf("failed enqueue changed queue: status=%d", got)
	}
	select {
	case <-wake:
		t.Fatal("failed persistence woke queue")
	default:
	}
	d.dir = t.TempDir()
	cleanupFixtureStore(t, d)
	if got := call(); got != 202 || len(d.data.Queue) != 1 {
		t.Fatalf("accepted enqueue missing: status=%d", got)
	}
	select {
	case <-wake:
	default:
		t.Fatal("accepted enqueue failed to wake waiters")
	}
	persisted, err := d.store.load()
	if err != nil || len(persisted.Queue) != 1 || persisted.Queue[0].ID != d.data.Queue[0].ID {
		t.Fatal("accepted queue data not readable from durable store", err)
	}
}
