package core

import (
	"errors"
	"os"
	"sync"
)

// flusher returns once the files, which stay open meanwhile, are on disk.
type flusher interface {
	sync(files ...*os.File) error
}

// flushGroup makes files durable together. While one flush runs, the files
// that arrive wait and share the next one, so a folder of small files costs a
// few disk flushes instead of several for each file.
type flushGroup struct {
	mu      sync.Mutex
	busy    bool
	waiting *flushBatch
	placing int // files getting their final name
	placed  sync.Cond
}

type flushBatch struct {
	files []*os.File
	lead  chan struct{} // the batch ahead is done; one waiter runs this one
	done  chan struct{}
	err   error
}

func (g *flushGroup) sync(files ...*os.File) error {
	g.mu.Lock()
	b := g.waiting
	if b == nil {
		b = &flushBatch{lead: make(chan struct{}, 1), done: make(chan struct{})}
		g.waiting = b
	}
	b.files = append(b.files, files...)
	if !g.busy {
		g.busy = true
		b.lead <- struct{}{}
	}
	g.mu.Unlock()
	select {
	case <-b.done:
		return b.err
	case <-b.lead:
	}
	g.mu.Lock()
	for g.placing > 0 {
		g.placed.L = &g.mu
		g.placed.Wait()
	}
	g.waiting = nil // later files join the next batch
	g.mu.Unlock()
	if len(b.files) == 1 {
		b.err = b.files[0].Sync()
	} else {
		b.err = syncTogether(b.files)
	}
	g.mu.Lock()
	if g.waiting != nil {
		g.waiting.lead <- struct{}{}
	} else {
		g.busy = false
	}
	g.mu.Unlock()
	close(b.done)
	return b.err
}

// place keeps the next flush waiting until the returned function is called. A
// name placed during a flush can wait for all of it, macOS above all, and then
// needs one more flush of its own.
func (g *flushGroup) place() func() {
	g.mu.Lock()
	g.placing++
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		g.placing--
		g.placed.Broadcast()
		g.mu.Unlock()
	}
}

// syncEach runs one flush for each file, side by side: the drive merges them.
func syncEach(files []*os.File, flush func(*os.File) error) error {
	errs := make([]error, len(files))
	var all sync.WaitGroup
	for i, f := range files {
		all.Go(func() { errs[i] = flush(f) })
	}
	all.Wait()
	return errors.Join(errs...)
}

// flushTogether waits until every member that is still at work wants a flush,
// and then runs one for all of them. Files that belong together would
// otherwise trickle into many small flushes, which hold up each other's names.
type flushTogether struct {
	by   flusher
	mu   sync.Mutex
	busy int // members at work, not waiting
	next *togetherBatch
}

type togetherBatch struct {
	files   []*os.File
	members int
	done    chan struct{}
	err     error
}

func (t *flushTogether) join() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.busy++
}

func (t *flushTogether) leave() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.busy--
	t.startLocked()
}

func (t *flushTogether) sync(files ...*os.File) error {
	t.mu.Lock()
	if t.next == nil {
		t.next = &togetherBatch{done: make(chan struct{})}
	}
	b := t.next
	b.files = append(b.files, files...)
	b.members++
	t.busy--
	t.startLocked()
	t.mu.Unlock()
	<-b.done
	return b.err
}

func (t *flushTogether) startLocked() {
	if t.busy > 0 || t.next == nil {
		return
	}
	b := t.next
	t.next, t.busy = nil, b.members
	go func() {
		b.err = t.by.sync(b.files...)
		close(b.done)
	}()
}
