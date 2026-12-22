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

func TestAutoSessionMetadataBeforePayload(t *testing.T) {
	v := autoSessionSnapshot()
	v.Policy.ExcludedApps = []string{"Password Tool"}
	items := []AutoObservation{
		{Revision: 1, OriginKnown: true, SourceApp: "editor"},
		{Revision: 1, OriginKnown: true, SourceApp: "editor"},
		{Revision: 2, SourceApp: "editor"},
		{Revision: 3, OriginKnown: true, SourceApp: " "},
		{Revision: 4, OriginKnown: true, SourceApp: "editor", Sensitive: true},
		{Revision: 5, OriginKnown: true, SourceApp: "editor", FromPeer: true},
		{Revision: 6, OriginKnown: true, SourceApp: " password tool "},
		{Revision: 5, OriginKnown: true, SourceApp: "editor"},
		{Revision: 7, OriginKnown: true, SourceApp: "editor"},
		{Revision: 7, OriginKnown: true, SourceApp: "editor"},
		{Revision: 8, OriginKnown: true, SourceApp: "editor"},
		{Revision: 9, OriginKnown: true, SourceApp: "editor"},
	}
	var gate AutoGate
	gate.ObserveRemote(time.Unix(999, 0), "remote fixture")
	probes, reads, publications := 0, 0, 0
	s := AutoSession{Gate: &gate, Snapshot: func(context.Context) (AutoSnapshot, error) { return v, nil },
		Probe: func(context.Context) (AutoObservation, error) { item := items[probes]; probes++; return item, nil },
		Read: func(_ context.Context, want AutoObservation, cap int) (string, error) {
			reads++
			if want != items[probes-1] || cap != 1024 {
				t.Fatal("lost provenance or cap")
			}
			switch want.Revision {
			case 7:
				return "", ErrAutoObservationChanged
			case 8:
				return "remote fixture", nil
			case 9:
				return "fresh fixture", nil
			default:
				t.Fatalf("disallowed revision read: %d", want.Revision)
				return "", nil
			}
		}, Publish: func(_ context.Context, target AutoTarget, gen uint64, text string) error {
			publications++
			if target != v.Trusted || gen != v.Generation || text != "fresh fixture" {
				t.Fatal("unexpected dispatch")
			}
			return errors.New("private fixture error")
		}}
	if err := s.Run(t.Context(), autoSessionTicks(len(items))); err != ErrAutoSessionUnavailable || probes != len(items) || reads != 3 || publications != 1 {
		t.Fatalf("Run: err=%v probes=%d reads=%d publications=%d", err, probes, reads, publications)
	}
}
func TestAutoSessionPolicyBoundaries(t *testing.T) {
	for _, phase := range []string{"disabled", "paused", "ineligible", "no pin", "zero generation", "canceled", "during probe", "during read", "cancel during read"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			v := autoSessionSnapshot()
			switch phase {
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
			case "canceled":
				cancel()
			}
			probes, reads := 0, 0
			s := AutoSession{Gate: &AutoGate{}, Snapshot: func(context.Context) (AutoSnapshot, error) { return v, nil },
				Probe: func(context.Context) (AutoObservation, error) {
					probes++
					if phase == "during probe" && probes == 2 {
						v.Eligible = false
						v.Generation++
					}
					return AutoObservation{Revision: uint64(probes), OriginKnown: true, SourceApp: "editor"}, nil
				}, Read: func(context.Context, AutoObservation, int) (string, error) {
					reads++
					if phase == "during read" {
						v.Eligible = false
						v.Generation++
					}
					if phase == "cancel during read" {
						cancel()
					}
					return "fixture", nil
				}, Publish: func(context.Context, AutoTarget, uint64, string) error { t.Fatal("unexpected publication"); return nil }}
			err := s.Run(ctx, autoSessionTicks(3))
			switch phase {
			case "during probe":
				if err != nil || probes != 2 || reads != 0 {
					t.Fatalf("err=%v probes=%d reads=%d", err, probes, reads)
				}
			case "cancel during read":
				if !errors.Is(err, context.Canceled) || probes != 2 || reads != 1 {
					t.Fatalf("err=%v probes=%d reads=%d", err, probes, reads)
				}
			case "during read":
				if err != nil || probes != 2 || reads != 1 {
					t.Fatalf("err=%v probes=%d reads=%d", err, probes, reads)
				}
			default:
				if phase == "canceled" {
					if !errors.Is(err, context.Canceled) {
						t.Fatal(err)
					}
				} else if err != nil {
					t.Fatal(err)
				}
				if probes != 0 || reads != 0 {
					t.Fatalf("ineligible touch: probes=%d reads=%d", probes, reads)
				}
			}
		})
	}
}
