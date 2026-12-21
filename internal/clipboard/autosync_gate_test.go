package clipboard

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestAutoGateConsentAndFilters(t *testing.T) {
	now := time.Unix(1000, 0)
	target := AutoTarget{"desk", strings.Repeat("a", 64)}
	p := AutoPolicy{Enabled: true, Target: target, MaxBytes: 128, ExcludedApps: []string{"Vault"}}
	sample := AutoSample{Text: "meeting notes", SourceApp: "editor"}
	cases := []struct {
		name   string
		change func(*AutoPolicy, *AutoTarget, *AutoSample)
	}{
		{"disabled", func(p *AutoPolicy, _ *AutoTarget, _ *AutoSample) { p.Enabled = false }},
		{"paused", func(p *AutoPolicy, _ *AutoTarget, _ *AutoSample) { p.Paused = true }},
		{"replaced pin", func(_ *AutoPolicy, x *AutoTarget, _ *AutoSample) { x.Fingerprint = strings.Repeat("b", 64) }},
		{"missing trust", func(_ *AutoPolicy, x *AutoTarget, _ *AutoSample) { *x = AutoTarget{} }},
		{"unknown source", func(_ *AutoPolicy, _ *AutoTarget, s *AutoSample) { s.SourceApp = "" }},
		{"excluded source", func(_ *AutoPolicy, _ *AutoTarget, s *AutoSample) { s.SourceApp = " vault " }},
		{"flagged secret", func(_ *AutoPolicy, _ *AutoTarget, s *AutoSample) { s.Sensitive = true }},
		{"heuristic secret", func(_ *AutoPolicy, _ *AutoTarget, s *AutoSample) { s.Text = "password: synthetic" }},
		{"remote", func(_ *AutoPolicy, _ *AutoTarget, s *AutoSample) { s.FromPeer = true }},
		{"over limit", func(p *AutoPolicy, _ *AutoTarget, _ *AutoSample) { p.MaxBytes = 1 }},
		{"invalid utf8", func(_ *AutoPolicy, _ *AutoTarget, s *AutoSample) { s.Text = string([]byte{255}) }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cp, ct, cs := p, target, sample
			c.change(&cp, &ct, &cs)
			var g AutoGate
			if g.Admit(now, cp, ct, cs) {
				t.Fatal("admitted disallowed clipboard")
			}
		})
	}
	var g AutoGate
	if !g.Admit(now, p, target, sample) {
		t.Fatal("first sample rejected")
	}
	if g.Admit(now.Add(time.Second), p, target, sample) {
		t.Fatal("duplicate admitted")
	}
	sample.Text = "new text"
	if g.Admit(now.Add(time.Millisecond), p, target, sample) {
		t.Fatal("rapid change admitted")
	}
	if !g.Admit(now.Add(time.Second), p, target, sample) {
		t.Fatal("change rejected after cooldown")
	}
}
func TestAutoGateEchoTTLAndSaturation(t *testing.T) {
	now := time.Unix(1000, 0)
	target := AutoTarget{"desk", strings.Repeat("a", 64)}
	p := AutoPolicy{Enabled: true, Target: target, MaxBytes: 128}
	var g AutoGate
	g.ObserveRemote(now, "remote sample")
	if g.Admit(now, p, target, AutoSample{Text: "remote sample"}) {
		t.Fatal("echo allowed")
	}
	if !g.Admit(now.Add(autoEchoTTL), p, target, AutoSample{Text: "remote sample"}) {
		t.Fatal("expired echo not released")
	}
	var full AutoGate
	for i := 0; i <= autoEchoLimit; i++ {
		full.ObserveRemote(now, fmt.Sprintf("synthetic sample %d", i))
	}
	if full.Admit(now, p, target, AutoSample{Text: "another sample"}) {
		t.Fatal("saturation failed open")
	}
	if !full.Admit(now.Add(autoEchoTTL), p, target, AutoSample{Text: "another sample"}) {
		t.Fatal("saturation not cleared")
	}
}
