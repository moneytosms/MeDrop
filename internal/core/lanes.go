package core

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
	satomic "sync/atomic"
	"time"
)

// A large file travels over several connections at once: a lost packet or a
// long round trip then holds up one of them, not the file. The main request is
// the ordinary PUT of the file with "X-Lanes: main"; "X-Lanes: side" requests
// for the same file only carry bytes. Each body is a series of blocks: 8 bytes
// of offset, 4 of length, then the content. Whichever lane is free takes the
// next block. The main lane ends with the file's SHA-256 as a block at the
// offset just past the content. The receiver puts the blocks in order before
// it writes them, so a staged copy is always the start of the file and resumes
// like any other.
const (
	laneHeader = "X-Lanes"
	laneCount  = 8 // offered by the receiver, and the most a sender uses
	laneBlock  = 1 << 20
	laneHead   = 12
	laneFrom   = 4 << 20  // with less left to send, one connection is as quick
	laneAhead  = 32 << 20 // how far a block may be ahead of the first missing one
	laneFiles  = 8        // received in lanes at once, as each may hold laneAhead in memory
)

// laneFeed hands a file's blocks to the lanes in order and hashes them on the side.
type laneFeed struct {
	ctx    context.Context
	file   *os.File
	opened os.FileInfo
	stream *progressReader

	mu    sync.Mutex
	next  int64
	ended bool
	queue chan *laneBody // blocks to hash, in file order; one per lane at most

	sum       []byte
	sumErr    error
	sumReady  chan struct{}
	afterRead func(sum string)
}

// newLaneFeed starts at offset. The part before it is only hashed.
func newLaneFeed(ctx context.Context, f *os.File, info os.FileInfo, offset int64, stream *progressReader, done func(string)) *laneFeed {
	l := &laneFeed{ctx: ctx, file: f, opened: info, stream: stream, next: offset, queue: make(chan *laneBody, laneCount), sumReady: make(chan struct{}), afterRead: done}
	go func() {
		defer close(l.sumReady)
		h := sha256.New()
		if n, err := io.Copy(h, contextReader{ctx: ctx, Reader: io.NewSectionReader(f, 0, offset)}); err != nil {
			l.sumErr = err
		} else if n != offset {
			l.sumErr = errors.New("source changed while sending")
		}
		for b := range l.queue {
			h.Write(b.block)
			b.hashed <- struct{}{}
		}
		l.sum = h.Sum(nil)
	}()
	return l
}

// close ends the hashing. Every lane must have stopped reading.
func (l *laneFeed) close() {
	l.mu.Lock()
	if !l.ended {
		l.ended = true
		close(l.queue)
	}
	l.mu.Unlock()
	<-l.sumReady
}

func (l *laneFeed) lane(main bool) *laneBody {
	return &laneBody{feed: l, main: main, hashed: make(chan struct{}, 1)}
}

// laneBody is the request body of one lane.
type laneBody struct {
	feed    *laneFeed
	main    bool
	buf     []byte
	block   []byte // the content now in buf
	hashed  chan struct{}
	pending bool // block is still being hashed
	out     []byte
	ended   bool
	started satomic.Bool // it carries part of the file
}

func (b *laneBody) Read(p []byte) (int, error) {
	if len(b.out) == 0 {
		if err := b.fill(); err != nil {
			return 0, err
		}
	}
	n := copy(p, b.out)
	b.out = b.out[n:]
	b.feed.stream.record(int64(n), time.Now())
	return n, nil
}

func (b *laneBody) fill() error {
	if b.pending {
		<-b.hashed
		b.pending = false
	}
	if b.ended {
		return io.EOF
	}
	l := b.feed
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ctx.Err(); err != nil {
		return err
	}
	size := l.opened.Size()
	if l.next < size && !l.ended {
		if b.buf == nil {
			b.buf = make([]byte, laneHead+laneBlock)
		}
		b.block = b.buf[laneHead:][:min(laneBlock, size-l.next)]
		if _, err := l.file.ReadAt(b.block, l.next); err != nil {
			return err
		}
		b.frame(l.next, len(b.block))
		l.next += int64(len(b.block))
		l.queue <- b
		b.pending = true
		b.started.Store(true)
		return nil
	}
	b.ended = true
	if !l.ended {
		l.ended = true
		close(l.queue)
	}
	if !b.main {
		return io.EOF
	}
	select {
	case <-l.sumReady:
	case <-l.ctx.Done():
		return l.ctx.Err()
	}
	if l.sumErr != nil {
		return l.sumErr
	}
	now, err := l.file.Stat()
	if err != nil {
		return err
	}
	if now.Size() != size || !now.ModTime().Equal(l.opened.ModTime()) {
		return errors.New("source changed while sending")
	}
	l.afterRead(hex.EncodeToString(l.sum))
	b.buf = append(make([]byte, laneHead), l.sum...)
	b.frame(size, len(l.sum))
	return nil
}

func (b *laneBody) frame(offset int64, n int) {
	binary.BigEndian.PutUint64(b.buf, uint64(offset))
	binary.BigEndian.PutUint32(b.buf[8:], uint32(n))
	b.out = b.buf[:laneHead+n]
}

// sendLanes sends what is left of a file. Side lanes join once their own
// connection stands; one that cannot connect costs nothing.
func sendLanes(ctx context.Context, c *http.Client, feed *laneFeed, lanes int, request func(context.Context, io.Reader) (*http.Request, error)) (*http.Response, error) {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	do := func(ctx context.Context, body *laneBody, name string) (*http.Response, error) {
		req, err := request(ctx, body)
		if err != nil {
			return nil, err
		}
		req.ContentLength = -1 // the lanes divide the file as they go
		req.Header.Set(laneHeader, name)
		if !body.main {
			// No block is taken along before the receiver has found the file.
			req.Header.Set("Expect", "100-continue")
		}
		return c.Do(req)
	}
	var side sync.WaitGroup
	var unused []func() // stops a side lane that carried nothing
	for range lanes - 1 {
		body := feed.lane(false)
		sideCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		unused = append(unused, func() {
			if !body.started.Load() {
				cancel()
			}
		})
		side.Go(func() {
			res, err := do(sideCtx, body, "side")
			if err == nil {
				res.Body.Close()
				if res.StatusCode != http.StatusOK {
					err = fmt.Errorf("receiver status %d", res.StatusCode)
				}
			}
			if err != nil && body.started.Load() {
				stop(err) // its blocks are lost, so start again from what arrived
			}
		})
	}
	res, err := do(ctx, feed.lane(true), "main")
	if err != nil || res.StatusCode != http.StatusCreated && res.StatusCode != http.StatusOK {
		if cause := context.Cause(ctx); err != nil && cause != nil {
			err = cause
		}
		stop(nil)
	}
	for _, f := range unused {
		f()
	}
	side.Wait()
	return res, err
}

// offeredLanes is how many lanes the receiver takes for one file.
func offeredLanes(h http.Header) int {
	n, _ := strconv.Atoi(h.Get(laneHeader))
	return min(n, laneCount)
}

// laneJoin puts the blocks of all lanes back in order. It is read by the
// request that owns the staged file.
type laneJoin struct {
	mu    sync.Mutex
	moved *sync.Cond
	first int64 // offset of the first block
	next  int64 // offset of the first block not yet read
	total int64
	ready map[int64][]byte
	lanes int // still carrying blocks
	free  [][]byte
	block []byte // being read
	rest  []byte // what is left of it
	sum   []byte
	err   error
}

func newLaneJoin(offset, total int64) *laneJoin {
	l := &laneJoin{first: offset, next: offset, total: total, ready: map[int64][]byte{}, lanes: 1}
	l.moved = sync.NewCond(&l.mu)
	return l
}

var errLaneData = errors.New("invalid lane data")

func (l *laneJoin) stop(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		l.err = err
	}
	l.moved.Broadcast()
}

// leave ends one lane. A block that is missing when none is left never comes.
func (l *laneJoin) leave(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lanes--
	if err == nil && l.lanes == 0 {
		err = io.ErrUnexpectedEOF
	}
	if l.err == nil {
		l.err = err
	}
	l.moved.Broadcast()
}

// take reads one lane until it ends.
func (l *laneJoin) take(r io.Reader, main bool) error {
	var head [laneHead]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err == io.EOF && !main {
			return nil
		} else if err != nil {
			return err
		}
		offset, n := int64(binary.BigEndian.Uint64(head[:])), int64(binary.BigEndian.Uint32(head[8:]))
		if offset == l.total && main && n == sha256.Size {
			sum := make([]byte, n)
			if _, err := io.ReadFull(r, sum); err != nil {
				return err
			}
			l.mu.Lock()
			l.sum = sum
			l.moved.Broadcast()
			l.mu.Unlock()
			_, err := io.ReadFull(r, head[:1])
			if err == io.EOF {
				return nil
			}
			return errLaneData
		}
		// Only whole blocks: many tiny ones would each hold on to a buffer.
		if offset < l.first || offset >= l.total || (offset-l.first)%laneBlock != 0 || n != min(laneBlock, l.total-offset) {
			return errLaneData
		}
		l.mu.Lock()
		for l.err == nil && offset > l.next+laneAhead {
			l.moved.Wait()
		}
		if l.err != nil || offset < l.next || l.ready[offset] != nil {
			defer l.mu.Unlock()
			if l.err != nil {
				return l.err
			}
			return errLaneData
		}
		var b []byte
		if k := len(l.free); k > 0 {
			b, l.free = l.free[k-1], l.free[:k-1]
		}
		l.mu.Unlock()
		if b == nil {
			b = make([]byte, laneBlock)
		}
		if _, err := io.ReadFull(r, b[:n]); err != nil {
			return err
		}
		l.mu.Lock()
		if offset < l.next || l.ready[offset] != nil {
			l.mu.Unlock()
			return errLaneData // another lane brought the same block
		}
		l.ready[offset] = b[:n]
		l.moved.Broadcast()
		l.mu.Unlock()
	}
}

func (l *laneJoin) Read(p []byte) (int, error) {
	if len(l.rest) == 0 {
		l.mu.Lock()
		if l.block != nil {
			l.free = append(l.free, l.block[:laneBlock])
			l.block = nil
		}
		for l.ready[l.next] == nil && l.err == nil && l.next < l.total {
			l.moved.Wait()
		}
		b := l.ready[l.next]
		if b == nil {
			defer l.mu.Unlock()
			if l.next == l.total {
				return 0, io.EOF
			}
			return 0, l.err
		}
		delete(l.ready, l.next)
		l.next += int64(len(b))
		l.block, l.rest = b, b
		l.moved.Broadcast()
		l.mu.Unlock()
	}
	n := copy(p, l.rest)
	l.rest = l.rest[n:]
	return n, nil
}

// digest waits for the sender's digest of the whole file.
func (l *laneJoin) digest() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for l.sum == nil && l.err == nil {
		l.moved.Wait()
	}
	if l.sum == nil {
		return nil, l.err
	}
	return l.sum, nil
}

func (d *daemon) lanesTaken() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.lanes) >= laneFiles
}

// joinLane serves a side lane: it adds its blocks to the file whose main
// request from the same device is being received.
func (d *daemon) joinLane(w http.ResponseWriter, r *http.Request, temp string) {
	var join *laneJoin
	for end := time.Now().Add(5 * time.Second); join == nil; time.Sleep(5 * time.Millisecond) {
		d.mu.Lock()
		if join = d.lanes[temp]; join != nil {
			join.mu.Lock()
			join.lanes++
			join.mu.Unlock()
		}
		d.mu.Unlock()
		if join == nil && (time.Now().After(end) || r.Context().Err() != nil) {
			http.Error(w, "no such transfer", http.StatusConflict)
			return
		}
	}
	err := join.take(r.Body, false)
	join.leave(err)
	if err != nil {
		http.Error(w, "incomplete transfer", http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// openLanes starts reading the main lane and lets side lanes join. The
// returned function ends all of it.
func (d *daemon) openLanes(w http.ResponseWriter, r *http.Request, temp string, offset, total int64) (*laneJoin, func()) {
	join := newLaneJoin(offset, total)
	d.mu.Lock()
	if d.lanes == nil {
		d.lanes = map[string]*laneJoin{}
	}
	d.lanes[temp] = join
	d.mu.Unlock()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		join.leave(join.take(r.Body, true))
	}()
	return join, func() {
		d.mu.Lock()
		delete(d.lanes, temp)
		d.mu.Unlock()
		join.stop(errors.New("transfer ended"))
		select {
		case <-ended:
		default: // it may be waiting for bytes nobody wants any more
			_ = http.NewResponseController(w).SetReadDeadline(time.Unix(1, 0))
			<-ended
		}
	}
}
