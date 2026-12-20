package syncplan

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
)

// Rolling sums are only candidate indexes; old bytes must compare exactly to
// the new bytes, and the caller still verifies the complete staged output.
const sumMod int64 = 65521

type rollingSum struct{ a, b int64 }

func sumBlock(p []byte) (s rollingSum) {
	for _, x := range p {
		s.a = (s.a + int64(x)) % sumMod
		s.b = (s.b + s.a) % sumMod
	}
	return
}
func (s rollingSum) slide(out, in byte, n int) rollingSum {
	a := (s.a - int64(out) + int64(in) + sumMod) % sumMod
	b := (s.b - int64(n)*int64(out) + a) % sumMod
	return rollingSum{a, (b + sumMod) % sumMod}
}
func (s rollingSum) key() uint32 { return uint32(s.a) | uint32(s.b)<<16 }

func writeShiftedDelta(ctx context.Context, dst io.Writer, source io.Reader, old *os.File, stats *ApplyStats) (total int64, err error) {
	size, e := old.Stat()
	if e != nil {
		return 0, e
	}
	// Avoid a signature table proportional to arbitrarily large inputs.
	if size.Size()/blockSize > 65536 {
		return writeDelta(ctx, dst, source, old, stats)
	}
	table := make(map[uint32][]int64)
	reuse := make([]byte, blockSize)
	for offset := int64(0); offset <= size.Size()-blockSize; offset += blockSize {
		if e = ctx.Err(); e != nil {
			return 0, e
		}
		if _, e = old.ReadAt(reuse, offset); e != nil {
			return 0, e
		}
		k := sumBlock(reuse).key()
		if len(table[k]) < 4 {
			table[k] = append(table[k], offset)
		}
	}
	if len(table) == 0 {
		return writeDelta(ctx, dst, source, old, stats)
	}
	input := bufio.NewReaderSize(reader{ctx, source}, blockSize)
	ring := make([]byte, blockSize)
	linear := make([]byte, blockSize)
	pending := make([]byte, 0, blockSize)
	write := func(p []byte, reused bool) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		n, e := dst.Write(p)
		total += int64(n)
		if e != nil {
			return e
		}
		if n != len(p) {
			return io.ErrShortWrite
		}
		if reused {
			stats.ReusedBytes += int64(n)
		} else {
			stats.ChangedBytes += int64(n)
		}
		return nil
	}
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		e := write(pending, false)
		pending = pending[:0]
		return e
	}
	for {
		n, e := io.ReadFull(input, ring)
		if e == io.EOF || e == io.ErrUnexpectedEOF {
			e = write(ring[:n], false)
			return total, e
		}
		if e != nil {
			return total, e
		}
		start := 0
		sum := sumBlock(ring)
		for {
			if e = ctx.Err(); e != nil {
				return total, e
			}
			matched := false
			if candidates := table[sum.key()]; len(candidates) > 0 {
				copy(linear, ring[start:])
				copy(linear[len(ring)-start:], ring[:start])
				for _, where := range candidates {
					if _, e = old.ReadAt(reuse, where); e != nil {
						return total, e
					}
					if bytes.Equal(linear, reuse) {
						matched = true
						break
					}
				}
			}
			if matched {
				if e = flush(); e != nil {
					return total, e
				}
				if e = write(reuse, true); e != nil {
					return total, e
				}
				break
			}
			next, e := input.ReadByte()
			if e == io.EOF {
				if e = flush(); e != nil {
					return total, e
				}
				if e = write(ring[start:], false); e != nil {
					return total, e
				}
				e = write(ring[:start], false)
				return total, e
			}
			if e != nil {
				return total, e
			}
			out := ring[start]
			pending = append(pending, out)
			if len(pending) == cap(pending) {
				if e = flush(); e != nil {
					return total, e
				}
			}
			ring[start] = next
			start = (start + 1) % blockSize
			sum = sum.slide(out, next, blockSize)
		}
	}
}
