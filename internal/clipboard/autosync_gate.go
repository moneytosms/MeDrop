package clipboard

import (
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"
)

const autoCooldown = 500 * time.Millisecond
const autoEchoTTL = 30 * time.Second
const autoEchoLimit = 64

type AutoTarget struct{ Name, Fingerprint string }
type AutoPolicy struct {
	Enabled, Paused bool
	Target          AutoTarget
	MaxBytes        int
	ExcludedApps    []string
}
type AutoSample struct {
	Text, SourceApp     string
	Sensitive, FromPeer bool
}

// AutoGate is policy-only. It must not trigger a send or an OS read.
// A caller must recheck current consent, pin, and permission at dispatch.
type AutoGate struct {
	mu             sync.Mutex
	lastAt         time.Time
	lastDigest     string
	lastTarget     AutoTarget
	saturatedUntil time.Time
	echoes         map[string]time.Time
}

var autoSensitiveText = regexp.MustCompile(`(?i)\b(password|passwd|passphrase|secret|token|api[_ -]?key|otp|pin)\s*[:=]\s*\S|\bbearer\s+\S+|-----begin [^-]{0,80}private key-----|^[0-9]{4,10}$`)

func (g *AutoGate) prune(now time.Time) {
	for d, until := range g.echoes {
		if !now.Before(until) {
			delete(g.echoes, d)
		}
	}
}

// ObserveRemote must be called before applying a remote item.
func (g *AutoGate) ObserveRemote(now time.Time, text string) {
	m, err := Describe("text", text)
	if err != nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prune(now)
	if g.echoes == nil {
		g.echoes = make(map[string]time.Time)
	}
	if _, exists := g.echoes[m.Digest]; !exists && len(g.echoes) >= autoEchoLimit {
		// Do not evict an unexpired digest and allow a feedback loop.
		g.saturatedUntil = now.Add(autoEchoTTL)
		return
	}
	g.echoes[m.Digest] = now.Add(autoEchoTTL)
}

// Admit reserves one text attempt, using a fresh trusted-peer snapshot, not
// discovery. A failed send is deliberately not retried by this policy.
func (g *AutoGate) Admit(now time.Time, p AutoPolicy, trusted AutoTarget, s AutoSample) bool {
	if !p.Enabled || p.Paused || p.Target.Name == "" || p.Target != trusted || s.Sensitive || s.FromPeer || p.MaxBytes < 1 || len(s.Text) > p.MaxBytes {
		return false
	}
	pin, err := hex.DecodeString(trusted.Fingerprint)
	if err != nil || len(pin) != 32 {
		return false
	}
	app := strings.TrimSpace(s.SourceApp)
	if len(p.ExcludedApps) > 0 && app == "" {
		return false
	}
	for _, x := range p.ExcludedApps {
		if strings.EqualFold(app, strings.TrimSpace(x)) {
			return false
		}
	}
	if autoSensitiveText.MatchString(strings.TrimSpace(s.Text)) {
		return false
	}
	meta, err := Describe("text", s.Text)
	if err != nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prune(now)
	if now.Before(g.saturatedUntil) {
		return false
	}
	if _, echo := g.echoes[meta.Digest]; echo {
		return false
	}
	if !g.lastAt.IsZero() && now.Sub(g.lastAt) < autoCooldown {
		return false
	}
	if g.lastTarget == trusted && g.lastDigest == meta.Digest {
		return false
	}
	g.lastAt, g.lastDigest, g.lastTarget = now, meta.Digest, trusted
	return true
}
