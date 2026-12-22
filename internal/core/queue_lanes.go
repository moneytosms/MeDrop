package core

import "time"

// The second outgoing worker is intentionally not a generic bulk worker.
// Reserve it for bounded single-file message payloads, so a slow file or
// offline route cannot delay a small message to another paired device.
const smallQueuePayloadLimit int64 = 64 << 10

func smallQueueJob(j Job) bool {
	switch j.Kind {
	case "text", "url", "clipboard":
	default:
		return false
	}
	return len(j.Files) == 1 && j.Files[0].Size >= 0 &&
		j.Files[0].Size <= smallQueuePayloadLimit
}

// Caller holds d.mu. Both workers reserve queue entries under this same lock.
// A cancelled or paused worker still counts as in flight until it returns;
// never overlap two native queue transfers to the same pinned identity.
// The general lane retains the first eligible queue ordering (including
// explicit prioritization); the auxiliary lane can only take small messages
// while the general lane is busy.
func (d *daemon) nextQueueJobLocked(now time.Time, smallOnly bool) int {
	if smallOnly && len(d.jobCancels) == 0 {
		return -1
	}
	activePins := map[string]bool{}
	for _, job := range d.data.Queue {
		if d.jobCancels[job.ID] != nil {
			activePins[job.TargetFingerprint] = true
		}
	}
	for i, job := range d.data.Queue {
		if job.Status != "queued" || job.elapsed(now) || now.Before(job.Next) ||
			d.jobCancels[job.ID] != nil || activePins[job.TargetFingerprint] {
			continue
		}
		if smallOnly && !smallQueueJob(job) {
			continue
		}
		return i
	}
	return -1
}
