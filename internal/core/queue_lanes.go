package core

import "time"

// Each device takes one large job and one small job at a time, so a small file
// never waits behind a large one. Two large ones would only slow each other on
// the same link. Different devices are served side by side.
const smallQueuePayloadLimit int64 = 100 << 20

const (
	// Workers that take any job, and so how many large ones can run at once.
	queueWorkers = 3
	// One more takes only small jobs, so large ones cannot occupy them all.
	smallQueueWorkers = 1
)

type queueSlot struct {
	pin   string
	small bool
}

func smallQueueJob(j Job) bool {
	left := smallQueuePayloadLimit
	for _, f := range j.Files {
		if f.Size < 0 || f.Size > left {
			return false
		}
		left -= f.Size
	}
	return len(j.Files) > 0
}

func slotOf(j Job) queueSlot { return queueSlot{j.TargetFingerprint, smallQueueJob(j)} }

// Caller holds d.mu. A cancelled or paused worker still counts as in flight
// until it returns.
func (d *daemon) activeSlotsLocked() map[queueSlot]bool {
	active := make(map[queueSlot]bool, len(d.jobCancels))
	for _, job := range d.data.Queue {
		if d.jobCancels[job.ID] != nil {
			active[slotOf(job)] = true
		}
	}
	return active
}

// Caller holds d.mu. All workers reserve queue entries under this same lock.
// The first eligible entry wins, including explicit prioritization.
func (d *daemon) nextQueueJobLocked(now time.Time, smallOnly bool) int {
	active := d.activeSlotsLocked()
	for i, job := range d.data.Queue {
		if job.Status != "queued" || job.elapsed(now) || now.Before(job.Next) ||
			d.jobCancels[job.ID] != nil || active[slotOf(job)] ||
			smallOnly && !smallQueueJob(job) {
			continue
		}
		return i
	}
	return -1
}
