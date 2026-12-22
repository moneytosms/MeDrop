package core

import (
	"context"
	"crypto/rand"
	"slices"
	"time"

	"deviceshare/internal/clipboard"
)

// Generations are process-local: no session or automatic offer survives
// restart. Every access is under d.mu.
func (d *daemon) autoGenerationLocked() uint64 {
	if d.clipboardAutoGeneration == 0 {
		d.clipboardAutoGeneration = 1
	}
	return d.clipboardAutoGeneration
}
func (d *daemon) invalidateClipboardAutoLocked(before ClipboardSettings) {
	c := d.data.Config.Clipboard
	d.invalidateClipboardSourceReceiveLocked(before, c)
	if before.AutoSync == c.AutoSync && before.Paused == c.Paused && before.AutoTargetPeer == c.AutoTargetPeer &&
		before.AutoTargetFingerprint == c.AutoTargetFingerprint && before.MaxPayloadBytes == c.MaxPayloadBytes &&
		slices.Equal(before.ExcludedApps, c.ExcludedApps) {
		return
	}
	d.clipboardAutoGeneration = d.autoGenerationLocked() + 1
	d.clipboardReviewRevision = random()
	d.clipboardSourceTicket = clipboardSourceTicket{}
	if o := d.clipboardOffer; o != nil && o.autoGeneration != 0 {
		d.clearClipboardOffer()
	}
}
func (d *daemon) clipboardAutoPolicyAllowsLocked(t clipboard.AutoTarget, generation uint64, size int) bool {
	c := d.data.Config.Clipboard
	return generation != 0 && generation == d.autoGenerationLocked() && c.AutoSync && !c.Paused &&
		t.Name == c.AutoTargetPeer && t.Fingerprint == c.AutoTargetFingerprint && d.clipboardAutoEligible(t.Name, t.Fingerprint) &&
		size > 0 && size <= c.MaxPayloadBytes && size <= clipboard.MaxTextBytes
}
func (d *daemon) clipboardAutoSnapshot(ctx context.Context) (clipboard.AutoSnapshot, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return clipboard.AutoSnapshot{}, e
	}
	c := d.data.Config.Clipboard
	target := clipboard.AutoTarget{Name: c.AutoTargetPeer, Fingerprint: c.AutoTargetFingerprint}
	eligible := d.clipboardAutoEligible(target.Name, target.Fingerprint)
	var trusted clipboard.AutoTarget
	if eligible {
		trusted = target
	}
	return clipboard.AutoSnapshot{
		Policy:  clipboard.AutoPolicy{Enabled: c.AutoSync, Paused: c.Paused, Target: target, MaxBytes: min(c.MaxPayloadBytes, clipboard.MaxTextBytes), ExcludedApps: slices.Clone(c.ExcludedApps)},
		Trusted: trusted, Eligible: eligible, Generation: d.autoGenerationLocked(),
	}, nil
}

// An automatic source may make one ephemeral offer to the current trusted
// target. The target must explicitly pull it. There is no disk queue or retry.
func (d *daemon) publishClipboardAuto(ctx context.Context, target clipboard.AutoTarget, generation uint64, text string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	meta, err := clipboard.Describe("text", text)
	if err != nil {
		return clipboard.ErrAutoSessionUnavailable
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !d.clipboardAutoPolicyAllowsLocked(target, generation, len(text)) {
		return clipboard.ErrAutoSessionUnavailable
	}
	now := time.Now()
	if o := d.clipboardOffer; o != nil {
		if now.Before(o.expires) {
			return clipboard.ErrAutoSessionUnavailable
		}
		d.clearClipboardOffer()
	}
	d.armClipboardOfferLocked(&clipboardOffer{id: rand.Text(), peer: target.Name, pin: target.Fingerprint, text: text, meta: meta, expires: now.Add(clipboardLease), autoGeneration: generation})
	return nil
}
