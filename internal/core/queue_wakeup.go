package core

import (
	"context"
	"time"
)

const (
	// Bound checks of absolute persisted wall-clock deadlines even if the
	// wall clock is adjusted after computing a monotonic timer.
	queueClockResample = 30 * time.Second
	// An overdue job whose expiry write failed is still barred from dispatch.
	// Retry that durable write later rather than busy-loop on its old deadline.
	queueExpiryRetry = time.Second
)

// Both lanes obtain a generation while holding the same lock as selection.
// Closing the generation broadcasts to every waiter, even if it has not yet
// entered select. No events accumulate while a lane performs a transfer.
// Caller holds d.mu.
func (d *daemon) queueWakeLocked() <-chan struct{} {
	if d.queueChanged == nil {
		d.queueChanged = make(chan struct{})
	}
	return d.queueChanged
}

// Signal only after committing an externally requested queue mutation, or
// changing an in-flight reservation. Caller holds d.mu.
func (d *daemon) signalQueueLocked() {
	if d.queueChanged != nil {
		close(d.queueChanged)
		d.queueChanged = nil
	}
}

// Return the earliest relevant retry or expiry when selection found nothing
// eligible. Jobs blocked by an active pin wait for reservation release, not a
// timer on their already-due retry. Paused entries can still expire. A durable
// expiry failure is retried on a bounded delay. Caller holds d.mu.
func (d *daemon) nextQueueDeadlineLocked(now time.Time, smallOnly bool) time.Time {
	var due time.Time
	consider := func(at time.Time) {
		if due.IsZero() || at.Before(due) {
			due = at
		}
	}
	activePins := make(map[string]bool, len(d.jobCancels))
	for _, job := range d.data.Queue {
		if d.jobCancels[job.ID] != nil {
			activePins[job.TargetFingerprint] = true
		}
	}
	for _, job := range d.data.Queue {
		if job.Status != "queued" && job.Status != "paused" {
			continue
		}
		if job.Expires != nil {
			expiry := *job.Expires
			if !now.Before(expiry) {
				consider(now.Add(queueExpiryRetry))
				continue
			}
			consider(expiry)
		}
		if job.Status != "queued" || d.jobCancels[job.ID] != nil ||
			activePins[job.TargetFingerprint] ||
			smallOnly && (len(d.jobCancels) == 0 || !smallQueueJob(job)) {
			continue
		}
		// All otherwise eligible ready jobs would have been selected already.
		if now.Before(job.Next) {
			consider(job.Next)
		}
	}
	return due
}

func waitQueueChange(ctx context.Context, wake <-chan struct{}, due time.Time) bool {
	if due.IsZero() {
		select {
		case <-ctx.Done():
			return false
		case <-wake:
			return ctx.Err() == nil
		}
	}
	timer := time.NewTimer(min(time.Until(due), queueClockResample))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-wake:
	case <-timer.C:
	}
	return ctx.Err() == nil
}
