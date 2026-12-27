package main

import (
	"context"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const (
	fileOpenBatchDelay = 150 * time.Millisecond
	fileOpenMaxPending = 257 // one above parseShareSelection's 256 limit so overflow is rejected
)

// fileOpenCollector buffers per-file callbacks (such as macOS OnFileOpen),
// waits for bursts to settle, validates them with parseShareSelection, and
// hands the validated batch to deliver once ready.
type fileOpenCollector struct {
	delay   time.Duration
	deliver func(context.Context, []string)

	flushMu sync.Mutex
	mu      sync.Mutex
	ctx     context.Context
	ready   bool
	stopped bool
	pending []string
	timer   *time.Timer
}

func newFileOpenCollector(delay time.Duration, deliver func(context.Context, []string)) *fileOpenCollector {
	return &fileOpenCollector{delay: delay, deliver: deliver}
}

func (c *fileOpenCollector) add(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	if len(c.pending) < fileOpenMaxPending {
		c.pending = append(c.pending, path)
	}
	if c.ready {
		c.resetTimerLocked()
	}
}

func (c *fileOpenCollector) setReady(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	c.ctx = ctx
	c.ready = true
	if len(c.pending) > 0 && c.timer == nil {
		c.resetTimerLocked()
	}
}

func (c *fileOpenCollector) resetTimerLocked() {
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(c.delay, c.flush)
}

func (c *fileOpenCollector) flush() {
	c.flushAndRun(nil)
}

func (c *fileOpenCollector) flushAndRun(fn func()) {
	c.flushMu.Lock()
	defer c.flushMu.Unlock()

	c.mu.Lock()
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	var batch []string
	var ctx context.Context
	if !c.stopped && len(c.pending) > 0 {
		batch = c.pending
		c.pending = nil
		ctx = c.ctx
	}
	c.mu.Unlock()

	if len(batch) > 0 {
		if paths, err := parseShareSelection(true, batch); err == nil && len(paths) > 0 {
			c.deliver(ctx, paths)
		}
	}
	if fn != nil {
		fn()
	}
}

func (c *fileOpenCollector) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.pending = nil
}

func appendUniquePaths(dst, src []string) []string {
	seen := make(map[string]bool, len(dst)+len(src))
	for _, p := range dst {
		seen[p] = true
	}
	for _, p := range src {
		if !seen[p] {
			seen[p] = true
			dst = append(dst, p)
		}
	}
	return dst
}

func (a *App) handleFileOpen(filePath string) {
	if a.fileOpens != nil {
		a.fileOpens.add(filePath)
	}
}

func (a *App) deliverFileOpens(ctx context.Context, paths []string) {
	a.fileOpenMu.Lock()
	if !a.initialSelectionRead {
		a.startupPaths = appendUniquePaths(a.startupPaths, paths)
		a.fileOpenMu.Unlock()
		return
	}
	a.fileOpenMu.Unlock()
	if ctx == nil {
		return
	}
	a.windowShown()
	wailsruntime.WindowUnminimise(ctx)
	wailsruntime.Show(ctx)
	wailsruntime.EventsEmit(ctx, "share-selection", paths)
}
