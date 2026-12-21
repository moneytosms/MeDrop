package clipboard

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func autoSessionTicks(n int) <-chan time.Time {
	ch := make(chan time.Time, n)
	for i := range n {
		ch <- time.Unix(1000+int64(i), 0)
	}
	close(ch)
	return ch
}
func autoSessionSnapshot() AutoSnapshot {
	p := AutoTarget{"desk", strings.Repeat("a", 64)}
	return AutoSnapshot{Policy: AutoPolicy{Enabled: true, Target: p, MaxBytes: 1024}, Trusted: p, Eligible: true, Generation: 1}
}
func TestAutoSessionNoReadBeforeEligibility(t *testing.T) {
	for _, why := range []string{"disabled", "paused", "ineligible", "no pin", "zero generation"} {
		t.Run(why, func(t *testing.T) {
			v := autoSessionSnapshot()
			switch why {
			case "disabled":
				v.Policy.Enabled = false
			case "paused":
				v.Policy.Paused = true
			case "ineligible":
				v.Eligible = false
			case "no pin":
				v.Policy.Target.Fingerprint = ""
				v.Trusted.Fingerprint = ""
			case "zero generation":
				v.Generation = 0
			}
			s := AutoSession{Gate: &AutoGate{}, Snapshot: func(context.Context) (AutoSnapshot, error) { return v, nil }, Source: func(context.Context, int) (AutoObservation, error) {
				t.Fatal("read without eligibility")
				return AutoObservation{}, nil
			}, Publish: func(context.Context, AutoTarget, uint64, string) error {
				t.Fatal("published without eligibility")
				return nil
			}}
			if err := s.Run(t.Context(), autoSessionTicks(1)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestAutoSessionRechecksAfterRead(t *testing.T) {
	v := autoSessionSnapshot()
	reads := 0
	s := AutoSession{Gate: &AutoGate{}, Snapshot: func(context.Context) (AutoSnapshot, error) { return v, nil }, Source: func(_ context.Context, maxBytes int) (AutoObservation, error) {
		if maxBytes != 1024 {
			t.Fatal("missing source limit")
		}
		reads++
		if reads == 2 {
			v.Eligible = false
			v.Generation++
		}
		return AutoObservation{Sample: AutoSample{Text: []string{"existing", "new"}[reads-1]}, Revision: uint64(reads), OriginKnown: true}, nil
	}, Publish: func(context.Context, AutoTarget, uint64, string) error { t.Fatal("stale target published"); return nil }}
	if err := s.Run(t.Context(), autoSessionTicks(3)); err != nil || reads != 2 {
		t.Fatalf("run %v reads %d", err, reads)
	}
}
func TestAutoSessionBaselineEchoAndNoRetry(t *testing.T) {
	v := autoSessionSnapshot()
	var g AutoGate
	g.ObserveRemote(time.Unix(999, 0), "recent remote text")
	items := []AutoObservation{
		{Sample: AutoSample{Text: "old clipboard"}, Revision: 1, OriginKnown: true},
		{Sample: AutoSample{Text: "recent remote text"}, Revision: 2, OriginKnown: true},
		{Sample: AutoSample{Text: "unknown origin"}, Revision: 3},
		{Sample: AutoSample{Text: "fresh user text"}, Revision: 4, OriginKnown: true},
	}
	reads, sends := 0, 0
	s := AutoSession{Gate: &g, Snapshot: func(context.Context) (AutoSnapshot, error) { return v, nil }, Source: func(context.Context, int) (AutoObservation, error) { item := items[reads]; reads++; return item, nil }, Publish: func(_ context.Context, target AutoTarget, gen uint64, text string) error {
		sends++
		if target != v.Trusted || gen != v.Generation || text != "fresh user text" {
			t.Fatal("wrong dispatch")
		}
		return errors.New("private fixture error")
	}}
	if err := s.Run(t.Context(), autoSessionTicks(5)); !errors.Is(err, ErrAutoSessionUnavailable) || reads != 4 || sends != 1 {
		t.Fatalf("run %v reads %d sends %d", err, reads, sends)
	}
}
func TestAutoSessionCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	v := autoSessionSnapshot()
	s := AutoSession{Gate: &AutoGate{}, Snapshot: func(context.Context) (AutoSnapshot, error) { return v, nil }, Source: func(context.Context, int) (AutoObservation, error) {
		t.Fatal("read after cancel")
		return AutoObservation{}, nil
	}, Publish: func(context.Context, AutoTarget, uint64, string) error { t.Fatal("unexpected publish"); return nil }}
	if err := s.Run(ctx, autoSessionTicks(1)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
