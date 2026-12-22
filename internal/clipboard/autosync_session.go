package clipboard

import (
	"context"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

var ErrAutoSessionUnavailable = errors.New("clipboard auto-sync session unavailable")

// ErrAutoObservationChanged means an adapter refused to read a stale revision.
var ErrAutoObservationChanged = errors.New("clipboard observation changed")

const autoSessionTimeout = 2 * time.Second

type AutoSnapshot struct {
	Policy     AutoPolicy
	Trusted    AutoTarget
	Eligible   bool
	Generation uint64
}
type AutoObservation struct {
	Revision                         uint64
	SourceApp                        string
	OriginKnown, Sensitive, FromPeer bool
}

// AutoPublish must atomically check the current consent, generation, exact pin
// and clipboard permission at commit. No alias lookup, retry or logging of text.
// Callbacks must honor cancellation and deadlines.
type AutoPublish func(context.Context, AutoTarget, uint64, string) error

type AutoSession struct {
	Snapshot func(context.Context) (AutoSnapshot, error)
	// All callbacks must honor context cancellation before access and throughout work.
	// Probe must obtain metadata without decoding or materializing clipboard text.
	Probe func(context.Context) (AutoObservation, error)
	// Read is a trusted built-in adapter hook, not an external credential or
	// way for callers to assert provenance. Verify the exact observation before
	// accessing any bytes, enforce the cap, and keep the read bound to that
	// observation through completion. Return ErrAutoObservationChanged without
	// content if the observation changes. An adapter without this guarantee
	// must not implement Read.
	Read    func(context.Context, AutoObservation, int) (string, error)
	Publish AutoPublish
	Gate    *AutoGate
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
	if s.Snapshot == nil || s.Probe == nil || s.Read == nil || s.Publish == nil || s.Gate == nil || ticks == nil {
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
			item, e := s.Probe(c)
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
			if !sameAutoConsent(first, fresh) {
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
			if !item.mayRead(fresh.Policy) || ctx.Err() != nil {
				continue
			}
			c, cancel = context.WithTimeout(ctx, autoSessionTimeout)
			payload, e := s.Read(c, item, fresh.Policy.MaxBytes)
			if e == nil {
				e = c.Err()
			}
			cancel()
			if errors.Is(e, ErrAutoObservationChanged) {
				continue
			}
			if e != nil {
				return fail()
			}
			dispatch, e := snapshot()
			if e != nil {
				return fail()
			}
			if !sameAutoConsent(fresh, dispatch) {
				generation, revision, target = 0, 0, AutoTarget{}
				continue
			}
			sample := AutoSample{Text: payload, SourceApp: item.SourceApp, Sensitive: item.Sensitive, FromPeer: item.FromPeer}
			if ctx.Err() != nil || !s.Gate.Admit(now, dispatch.Policy, dispatch.Trusted, sample) {
				continue
			}
			c, cancel = context.WithTimeout(ctx, autoSessionTimeout)
			e = s.Publish(c, dispatch.Trusted, dispatch.Generation, payload)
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

func sameAutoConsent(first, next AutoSnapshot) bool {
	return next.available() && next.Generation == first.Generation && next.Trusted == first.Trusted &&
		next.Policy.MaxBytes == first.Policy.MaxBytes && slices.Equal(next.Policy.ExcludedApps, first.Policy.ExcludedApps)
}
func (item AutoObservation) mayRead(policy AutoPolicy) bool {
	app := strings.TrimSpace(item.SourceApp)
	if !item.OriginKnown || app == "" || item.Sensitive || item.FromPeer {
		return false
	}
	for _, excluded := range policy.ExcludedApps {
		if strings.EqualFold(app, strings.TrimSpace(excluded)) {
			return false
		}
	}
	return true
}
