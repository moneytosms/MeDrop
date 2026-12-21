package core

import (
	"path/filepath"
	"testing"
	"time"
)

func TestQueueDeadline(t *testing.T) {
	now := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	for _, input := range []string{"", "-1s", "0s", "900ms", "721h", "invalid"} {
		if got, err := transferDeadline(now, input); err == nil || got != nil {
			t.Errorf("%q unexpectedly accepted", input)
		}
	}
	if got, err := transferDeadline(now, "never"); err != nil || got != nil {
		t.Fatalf("never: %v, %v", got, err)
	}
	got, err := transferDeadline(now, "1s")
	if err != nil || !got.Equal(now.Add(time.Second)) {
		t.Fatalf("1s: %v, %v", got, err)
	}
	j := Job{Expires: got}
	if j.elapsed(now) || !j.elapsed(*got) {
		t.Fatal("deadline boundary is not exact")
	}
}

func TestQueueExpiryRollsBackWhenPersistenceFails(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Second)
	d := daemon{dir: filepath.Join(t.TempDir(), "missing"), data: db{Queue: []Job{
		{ID: "paused", Status: "paused", Expires: &past},
		{ID: "active", Status: "sending", Expires: &past},
	}}}
	d.expireJobsLocked(now)
	if d.data.Queue[0].Status != "paused" || !d.data.Queue[0].elapsed(now) || d.data.Queue[1].Status != "sending" {
		t.Fatal("failed persistence did not roll back or active transfer was touched")
	}
	d.dir = t.TempDir()
	cleanupFixtureStore(t, &d)
	d.expireJobsLocked(now)
	if d.data.Queue[0].Status != "expired" || d.data.Queue[1].Status != "sending" {
		t.Fatal("expiry must apply only to waiting jobs")
	}
}
