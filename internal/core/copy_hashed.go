package core

import (
	"hash"
	"io"
	"os"
)

const copyBlock = 1 << 20

// copyHashed writes the next n bytes of src to the end of dst and adds them to
// h. Hashing takes as long as everything else together, so for more than one
// block it runs on a core of its own. What arrived before an error is kept.
func copyHashed(dst *os.File, h hash.Hash, src io.Reader, at, n int64) (copied int64, err error) {
	hashed := func(b []byte) { h.Write(b) }
	written := func(int64) {}
	free := make(chan []byte, 4)
	free <- make([]byte, min(n, copyBlock))
	if n > copyBlock {
		full, done := make(chan []byte, cap(free)), make(chan struct{})
		go func() {
			defer close(done)
			for b := range full {
				h.Write(b)
				free <- b[:cap(b)]
			}
		}()
		for len(free) < cap(free) {
			free <- make([]byte, copyBlock)
		}
		hashed = func(b []byte) { full <- b }
		defer func() { close(full); <-done }()
		// Bytes also start for the drive early and on the side.
		ends, flushed := make(chan int64, 1), make(chan struct{})
		go func() {
			defer close(flushed)
			from := at
			for end := range ends {
				startFlush(dst, from, end-from)
				from = end
			}
		}()
		written = func(end int64) {
			if (end-at)%(8*copyBlock) == 0 {
				select {
				case ends <- end:
				default: // the drive is behind; the next one covers this too
				}
			}
		}
		defer func() { close(ends); <-flushed }()
	}
	for copied < n && err == nil {
		b := <-free
		var got int
		got, err = io.ReadFull(src, b[:min(int64(len(b)), n-copied)])
		wrote, e := dst.Write(b[:got])
		hashed(b[:wrote])
		copied += int64(wrote)
		if e != nil {
			err = e
		}
		written(at + copied)
	}
	return copied, err
}
