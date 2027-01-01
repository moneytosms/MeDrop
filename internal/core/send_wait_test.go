package core

import (
	"testing"
	"time"
)

func TestApprovalIsAskedOftenAtFirst(t *testing.T) {
	d := &daemon{dir: t.TempDir()}
	t.Cleanup(func() { d.store.Close() })
	d.data.Queue = []Job{{ID: "x", Status: "sending"}}
	ask := func(within time.Duration) {
		t.Helper()
		d.data.Queue[0].Status = "sending"
		before := time.Now()
		d.applySendOutcomeLocked(Job{ID: "x"}, Peer{}, "", nil, errAwaitingApproval, false)
		j := d.data.Queue[0]
		if wait := j.Next.Sub(before); j.Status != "queued" || j.Attempts != 0 || wait < within || wait > within+time.Second/4 {
			t.Fatalf("status %s, attempts %d, next in %v, want %v", j.Status, j.Attempts, wait, within)
		}
	}
	ask(approvalSoon)
	ask(approvalSoon)
	d.data.Queue[0].awaitingSince = time.Now().Add(-approvalSoonTime)
	ask(approvalPoll)
}
