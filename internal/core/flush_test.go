package core

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Every waiter returns, and a failed flush reaches the one who asked.
func TestFlushGroup(t *testing.T) {
	var g flushGroup
	dir := t.TempDir()
	var all sync.WaitGroup
	for i := range 64 {
		all.Go(func() {
			f, err := os.Create(filepath.Join(dir, strconv.Itoa(i)))
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			if err := g.sync(f); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	closed, err := os.Create(filepath.Join(dir, "closed"))
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	if g.sync(closed) == nil {
		t.Fatal("a file that cannot be flushed was reported as durable")
	}
}

type countedFlushes struct {
	mu    sync.Mutex
	sizes []int
}

func (c *countedFlushes) sync(files ...*os.File) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sizes = append(c.sizes, len(files))
	return nil
}

// Members that belong together share each flush, also when one gives up.
func TestFlushTogether(t *testing.T) {
	var by countedFlushes
	g := &flushTogether{by: &by, busy: 1}
	var all sync.WaitGroup
	for i := range 20 {
		g.join()
		all.Go(func() {
			defer g.leave()
			for range 2 {
				if i == 0 {
					return
				}
				if err := g.sync(nil); err != nil {
					t.Error(err)
				}
			}
		})
	}
	g.leave()
	all.Wait()
	if len(by.sizes) != 2 || by.sizes[0] != 19 || by.sizes[1] != 19 {
		t.Fatalf("flushes of %v files", by.sizes)
	}
}

// A flush waits for a name that is being placed.
func TestFlushWaitsForNames(t *testing.T) {
	var g flushGroup
	f, err := os.Create(filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	placed := g.place()
	done := make(chan error, 1)
	go func() { done <- g.sync(f) }()
	select {
	case <-done:
		t.Fatal("flushed while a name was being placed")
	case <-time.After(50 * time.Millisecond):
	}
	placed()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
