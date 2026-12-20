package core

import (
	"errors"
	"time"
)

const maxQueueLifetime = 30 * 24 * time.Hour

func transferDeadline(now time.Time, lifetime string) (*time.Time, error) {
	if lifetime == "never" {
		return nil, nil
	}
	window, err := time.ParseDuration(lifetime)
	if err != nil || window < time.Second || window > maxQueueLifetime {
		return nil, errors.New("expiry must be never or a duration between 1s and 720h")
	}
	deadline := now.Add(window)
	return &deadline, nil
}

func (j Job) elapsed(now time.Time) bool {
	return j.Expires != nil && !now.Before(*j.Expires)
}

func (j Job) terminal() bool {
	return j.Status == "complete" || j.Status == "failed" || j.Status == "cancelled" || j.Status == "expired"
}

// Caller holds d.mu. A write failure leaves the old state in memory; the
// scheduler still refuses to start any entry past its persisted deadline.
func (d *daemon) expireJobsLocked(now time.Time) {
	var changed []int
	var old []Job
	for i := range d.data.Queue {
		j := &d.data.Queue[i]
		if (j.Status == "queued" || j.Status == "paused") && j.elapsed(now) {
			changed = append(changed, i)
			old = append(old, *j)
			j.Status = "expired"
			j.Error = "queue deadline elapsed before dispatch"
		}
	}
	if len(changed) > 0 {
		if err := d.save(); err != nil {
			for i, j := range changed {
				d.data.Queue[j] = old[i]
			}
		}
	}
}
