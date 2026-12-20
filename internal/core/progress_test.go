package core

import (
	"strings"
	"testing"
	"time"
)

func TestProgressRateAndAcknowledgement(t *testing.T) {
	p := newTransferProgress(Job{ID: "test", Files: []File{{Size: 1000}, {Size: 200}}})
	start := time.Now()
	first := p.streaming(strings.NewReader(""), 1000, 300, start).(*progressReader)
	first.record(200, start.Add(time.Second))
	s := p.snapshot(start.Add(time.Second))
	if s.Phase != "streaming" || s.TotalBytes != 1200 || s.StreamedBytes != 500 || s.AcknowledgedBytes != 0 || s.ResumeOffsetBytes != 300 ||
		s.BytesPerSecond == nil || *s.BytesPerSecond != 200 || s.ETASeconds == nil || *s.ETASeconds != 4 {
		t.Fatalf("wrong resumed stream snapshot: %+v", s)
	}
	idle := p.snapshot(start.Add(4 * time.Second))
	if idle.BytesPerSecond != nil || idle.ETASeconds != nil {
		t.Fatalf("stalled stream had rate or ETA: %+v", idle)
	}
	first.record(500, start.Add(5*time.Second))
	s = p.snapshot(start.Add(5 * time.Second))
	if s.Phase != "awaiting_receipt" || s.StreamedBytes != 1000 || s.AcknowledgedBytes != 0 || s.ETASeconds != nil {
		t.Fatalf("bytes read were mistaken for an acknowledgment: %+v", s)
	}
	p.acknowledge(1000)
	p.preparing()
	s = p.snapshot(start.Add(6 * time.Second))
	if s.Phase != "preparing" || s.StreamedBytes != 1000 || s.AcknowledgedBytes != 1000 {
		t.Fatalf("previous file acknowledgment lost: %+v", s)
	}
	p.newRoute()
	second := p.streaming(strings.NewReader(""), 1000, 400, start).(*progressReader)
	first.record(1000, start.Add(7*time.Second))
	s = p.snapshot(start.Add(7 * time.Second))
	if s.StreamedBytes != 400 || s.ResumeOffsetBytes != 400 || s.AcknowledgedBytes != 0 || s.BytesPerSecond != nil || second.read != 0 {
		t.Fatalf("old writer or route leaked into new attempt: %+v", s)
	}
}

func TestZeroLengthUploadWaitsForReceipt(t *testing.T) {
	p := newTransferProgress(Job{ID: "zero", Files: []File{{Size: 0}}})
	now := time.Now()
	p.streaming(strings.NewReader(""), 0, 0, now)
	s := p.snapshot(now)
	if s.Phase != "awaiting_receipt" || s.TotalBytes != 0 || s.StreamedBytes != 0 || s.AcknowledgedBytes != 0 || s.BytesPerSecond != nil || s.ETASeconds != nil {
		t.Fatalf("zero length stream must still wait for receipt: %+v", s)
	}
}
