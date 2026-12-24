package core

import (
	"io"
	"math"
	"slices"
	"sync"
	"time"
)

// Only the local queue response includes a progress snapshot. It is never
// persisted and does not affect resume negotiations or delivery decisions.
type queueEntry struct {
	Job
	Progress *progressSnapshot `json:"progress,omitempty"`
}

type progressSnapshot struct {
	Phase             string   `json:"phase"`
	TotalBytes        int64    `json:"total_bytes"`
	StreamedBytes     int64    `json:"streamed_bytes"`
	AcknowledgedBytes int64    `json:"acknowledged_bytes"`
	ResumeOffsetBytes int64    `json:"resume_offset_bytes"`
	BytesPerSecond    *float64 `json:"bytes_per_second"`
	ETASeconds        *float64 `json:"eta_seconds"`
}

type transferProgress struct {
	mu           sync.Mutex
	id           string
	total, acked int64
	phase        string
	streams      []*progressReader // files in flight on the current route
}

type progressReader struct {
	io.Reader
	progress              *transferProgress
	size, offset, read    int64
	started, lastBodyRead time.Time
}

func addPayloadBytes(a, b int64) int64 {
	if b <= 0 {
		return a
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func newTransferProgress(j Job) *transferProgress {
	p := &transferProgress{id: j.ID, phase: "preparing"}
	for _, f := range j.Files {
		p.total = addPayloadBytes(p.total, f.Size)
	}
	return p
}

func (p *transferProgress) newRoute() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.acked, p.phase, p.streams = 0, "preparing", nil
}

func (p *transferProgress) preparing() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.phase = "preparing"
}

// acknowledge records one verified receipt and retires that file's stream.
// The stream is nil when the receiver already had the complete file.
func (p *transferProgress) acknowledge(n int64, r *progressReader) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.acked = min(p.total, addPayloadBytes(p.acked, n))
	p.phase = "awaiting_receipt"
	p.streams = slices.DeleteFunc(p.streams, func(v *progressReader) bool { return v == r })
}

func (p *transferProgress) discard(r *progressReader) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.streams = slices.DeleteFunc(p.streams, func(v *progressReader) bool { return v == r })
}

func (p *transferProgress) streaming(r io.Reader, size, offset int64, now time.Time) *progressReader {
	p.mu.Lock()
	defer p.mu.Unlock()
	stream := &progressReader{Reader: r, progress: p, size: size, offset: offset, started: now}
	p.streams = append(p.streams, stream)
	return stream
}

func (r *progressReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if n > 0 {
		r.record(int64(n), time.Now())
	}
	return n, err
}

func (r *progressReader) record(n int64, now time.Time) {
	p := r.progress
	p.mu.Lock()
	defer p.mu.Unlock()
	// A transport writer may finish asynchronously after an HTTP error.
	// Never let an old body advance the currently presented file or route.
	if !slices.Contains(p.streams, r) {
		return
	}
	r.read = min(r.size-r.offset, addPayloadBytes(r.read, n))
	r.lastBodyRead = now
}

func (p *transferProgress) snapshot(now time.Time) progressSnapshot {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := progressSnapshot{Phase: p.phase, TotalBytes: p.total, StreamedBytes: p.acked, AcknowledgedBytes: p.acked}
	if len(p.streams) > 0 {
		out.Phase = "awaiting_receipt"
	}
	rate := 0.0
	for _, r := range p.streams {
		out.ResumeOffsetBytes = addPayloadBytes(out.ResumeOffsetBytes, r.offset)
		out.StreamedBytes = min(p.total, addPayloadBytes(out.StreamedBytes, r.offset+r.read))
		if r.offset+r.read >= r.size {
			continue
		}
		out.Phase = "streaming"
		if elapsed := now.Sub(r.started); elapsed >= 500*time.Millisecond && r.read > 0 && now.Sub(r.lastBodyRead) <= 2*time.Second {
			// Offset bytes came from the receiver's staging report, not
			// from this attempt. Exclude them from the measured rate.
			rate += float64(r.read) / elapsed.Seconds()
		}
	}
	if rate > 0 && out.StreamedBytes < out.TotalBytes {
		eta := math.Ceil(float64(out.TotalBytes-out.StreamedBytes) / rate)
		out.BytesPerSecond, out.ETASeconds = &rate, &eta
	}
	return out
}
