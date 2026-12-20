package syncplan

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
)

const DeltaBlockSize = 64 * 1024
const MaxDeltaSignatures = 65536

type BlockSignature struct {
	Offset int64
	Weak   uint32
	Strong [32]byte
}
type DeltaOp struct {
	Offset int64
	Data   []byte
	Reuse  bool
}
type DeltaStats struct {
	ReusedBytes, LiteralBytes int64
	SHA256                    [32]byte
}

func SignBlocks(ctx context.Context, old io.ReaderAt, size int64) ([]BlockSignature, error) {
	if size < 0 {
		return nil, fmt.Errorf("negative baseline size")
	}
	count := size / DeltaBlockSize
	if count > MaxDeltaSignatures {
		return nil, nil
	}
	out := make([]BlockSignature, 0, count)
	p := make([]byte, DeltaBlockSize)
	for i := int64(0); i < count; i++ {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		offset := i * DeltaBlockSize
		if _, e := old.ReadAt(p, offset); e != nil {
			return nil, e
		}
		out = append(out, BlockSignature{Offset: offset, Weak: sumBlock(p).key(), Strong: sha256.Sum256(p)})
	}
	return out, nil
}

// PlanDelta emits bounded operations. Copy literal Data if retaining it past emit.
func PlanDelta(ctx context.Context, source io.Reader, sigs []BlockSignature, emit func(DeltaOp) error) (stats DeltaStats, err error) {
	if len(sigs) > MaxDeltaSignatures {
		return stats, fmt.Errorf("too many delta signatures")
	}
	index := make(map[uint32]map[[32]byte]int64)
	for i, s := range sigs {
		if s.Offset != int64(i)*DeltaBlockSize {
			return stats, fmt.Errorf("invalid delta signature offset")
		}
		m := index[s.Weak]
		if m == nil {
			m = make(map[[32]byte]int64)
			index[s.Weak] = m
		}
		if _, ok := m[s.Strong]; !ok {
			m[s.Strong] = s.Offset
		}
	}
	h := sha256.New()
	input := bufio.NewReaderSize(io.TeeReader(reader{ctx, source}, h), DeltaBlockSize)
	pending := make([]byte, 0, DeltaBlockSize)
	send := func(op DeltaOp) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		if e := emit(op); e != nil {
			return e
		}
		if op.Reuse {
			stats.ReusedBytes += DeltaBlockSize
		} else {
			stats.LiteralBytes += int64(len(op.Data))
		}
		return nil
	}
	finish := func() (DeltaStats, error) { copy(stats.SHA256[:], h.Sum(nil)); return stats, nil }
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		e := send(DeltaOp{Data: pending})
		pending = pending[:0]
		return e
	}
	ring := make([]byte, DeltaBlockSize)
	linear := make([]byte, DeltaBlockSize)
	for {
		n, e := io.ReadFull(input, ring)
		if e != nil && e != io.EOF && e != io.ErrUnexpectedEOF {
			return stats, e
		}
		if n == 0 {
			return finish()
		}
		if len(index) == 0 || n < DeltaBlockSize {
			if e = send(DeltaOp{Data: ring[:n]}); e != nil {
				return stats, e
			}
			if n < DeltaBlockSize {
				return finish()
			}
			continue
		}
		first := 0
		// Cap strong-candidate work in a literal window even for adversarial signatures.
		strongChecks := 0
		sum := sumBlock(ring)
		for {
			if e = ctx.Err(); e != nil {
				return stats, e
			}
			if m := index[sum.key()]; m != nil && strongChecks < 32 {
				strongChecks++
				copy(linear, ring[first:])
				copy(linear[len(ring)-first:], ring[:first])
				if offset, ok := m[sha256.Sum256(linear)]; ok {
					if e = flush(); e != nil {
						return stats, e
					}
					if e = send(DeltaOp{Reuse: true, Offset: offset}); e != nil {
						return stats, e
					}
					break
				}
			}
			next, e := input.ReadByte()
			if e == io.EOF {
				if e = flush(); e != nil {
					return stats, e
				}
				if e = send(DeltaOp{Data: ring[first:]}); e != nil {
					return stats, e
				}
				if first > 0 {
					if e = send(DeltaOp{Data: ring[:first]}); e != nil {
						return stats, e
					}
				}
				return finish()
			}
			if e != nil {
				return stats, e
			}
			out := ring[first]
			pending = append(pending, out)
			if len(pending) == cap(pending) {
				strongChecks = 0
				if e = flush(); e != nil {
					return stats, e
				}
			}
			ring[first] = next
			first = (first + 1) % DeltaBlockSize
			sum = sum.slide(out, next, DeltaBlockSize)
		}
	}
}

// RebuildDelta is filesystem-agnostic; out must be a disposable staged destination.
// A nil error means the exact planned size and digest were verified.
func RebuildDelta(ctx context.Context, out io.Writer, old io.ReaderAt, oldSize, expectedSize int64, expectedSHA [32]byte, next func() (DeltaOp, error)) (stats DeltaStats, err error) {
	if oldSize < 0 || expectedSize < 0 {
		return stats, fmt.Errorf("invalid delta size")
	}
	h := sha256.New()
	block := make([]byte, DeltaBlockSize)
	var written int64
	for {
		if e := ctx.Err(); e != nil {
			return stats, e
		}
		op, e := next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return stats, e
		}
		data := op.Data
		if op.Reuse {
			if len(data) != 0 || old == nil || op.Offset < 0 || op.Offset%DeltaBlockSize != 0 || oldSize < DeltaBlockSize || op.Offset > oldSize-DeltaBlockSize || expectedSize-written < DeltaBlockSize {
				return stats, fmt.Errorf("invalid delta reference")
			}
			if _, e = old.ReadAt(block, op.Offset); e != nil {
				return stats, e
			}
			data = block
		} else if op.Offset != 0 || len(data) == 0 || len(data) > DeltaBlockSize {
			return stats, fmt.Errorf("invalid delta literal")
		}
		if int64(len(data)) > expectedSize-written {
			return stats, fmt.Errorf("delta exceeds declared size")
		}
		n, e := out.Write(data)
		if e != nil {
			return stats, e
		}
		if n != len(data) {
			return stats, io.ErrShortWrite
		}
		_, _ = h.Write(data)
		written += int64(n)
		if op.Reuse {
			stats.ReusedBytes += int64(n)
		} else {
			stats.LiteralBytes += int64(n)
		}
	}
	copy(stats.SHA256[:], h.Sum(nil))
	if written != expectedSize || expectedSHA != stats.SHA256 {
		return stats, fmt.Errorf("delta failed output integrity check")
	}
	return stats, nil
}
