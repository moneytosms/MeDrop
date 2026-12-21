package clipboard

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"time"
)

var ErrAutoSessionUnavailable = errors.New("clipboard auto-sync session unavailable")

const autoSessionTimeout = 2 * time.Second

type AutoSnapshot struct {
	Policy     AutoPolicy
	Trusted    AutoTarget
	Eligible   bool
	Generation uint64
}
type AutoObservation struct {
	Sample      AutoSample
	Revision    uint64
	OriginKnown bool
}

// AutoPublish must atomically check the current consent, generation, exact pin
// and clipboard permission at commit. No alias lookup, retry or logging of text.
// Callbacks must honor cancellation and deadlines.
type AutoPublish func(context.Context, AutoTarget, uint64, string) error

type AutoSession struct {
	Snapshot func(context.Context) (AutoSnapshot, error)
	Source   func(context.Context, int) (AutoObservation, error)
	Publish  AutoPublish
	Gate     *AutoGate
}

func (x AutoSnapshot) available() bool {
	if !x.Eligible || x.Generation == 0 || !x.Policy.Enabled || x.Policy.Paused || x.Policy.MaxBytes < 1 ||
		x.Trusted.Name == "" || x.Policy.Target != x.Trusted || len(x.Trusted.Fingerprint) != 64 {
		return false
	}
	_, err := hex.DecodeString(x.Trusted.Fingerprint)
	return err == nil
}

// Run is a self-contained session policy loop, not an installed OS watcher.
// Adapters must provide a monotonic clipboard revision and mark origin known
// only when proven. The first revision per consent generation is a baseline.
func (s AutoSession) Run(ctx context.Context, ticks <-chan time.Time) error {
	if s.Snapshot == nil || s.Source == nil || s.Publish == nil || s.Gate == nil || ticks == nil {
		return ErrAutoSessionUnavailable
	}
	snapshot := func() (AutoSnapshot, error) {
		c, cancel := context.WithTimeout(ctx, autoSessionTimeout)
		defer cancel()
		v, e := s.Snapshot(c)
		if e == nil {
			e = c.Err()
		}
		return v, e
	}
	var generation, revision uint64
	var target AutoTarget
	fail := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		return ErrAutoSessionUnavailable
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now, ok := <-ticks:
			if !ok {
				return ctx.Err()
			}
			if e := ctx.Err(); e != nil {
				return e
			}
			first, e := snapshot()
			if e != nil {
				return fail()
			}
			if !first.available() {
				generation, revision = 0, 0
				target = AutoTarget{}
				continue
			}
			c, cancel := context.WithTimeout(ctx, autoSessionTimeout)
			item, e := s.Source(c, first.Policy.MaxBytes)
			if e == nil {
				e = c.Err()
			}
			cancel()
			if e != nil || item.Revision == 0 {
				return fail()
			}
			fresh, e := snapshot()
			if e != nil {
				return fail()
			}
			if !fresh.available() || fresh.Generation != first.Generation || fresh.Trusted != first.Trusted ||
				fresh.Policy.MaxBytes != first.Policy.MaxBytes || !slices.Equal(fresh.Policy.ExcludedApps, first.Policy.ExcludedApps) {
				generation, revision = 0, 0
				target = AutoTarget{}
				continue
			}
			if generation != fresh.Generation || target != fresh.Trusted {
				generation, revision, target = fresh.Generation, item.Revision, fresh.Trusted
				continue
			}
			if item.Revision <= revision {
				continue
			}
			revision = item.Revision
			if !item.OriginKnown || ctx.Err() != nil || !s.Gate.Admit(now, fresh.Policy, fresh.Trusted, item.Sample) {
				continue
			}
			c, cancel = context.WithTimeout(ctx, autoSessionTimeout)
			e = s.Publish(c, fresh.Trusted, fresh.Generation, item.Sample.Text)
			if e == nil {
				e = c.Err()
			}
			cancel()
			if e != nil {
				return fail()
			}
		}
	}
}
