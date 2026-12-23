package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
)

// One-file lookahead overlaps a substantive source digest with the preceding
// transfer. Keep at most two source descriptors and one hashing goroutine per
// job. Tiny files stay on the serial path; concurrency would add overhead
// without avoiding a material digest pass. Large individual files also stay
// serial to avoid competing long sequential reads on the same source disk.
const (
	sendLookaheadMinBytes = 4 << 20
	sendLookaheadMaxBytes = 32 << 20
)

func lookaheadEligible(current, next File) bool {
	return lookaheadSupported &&
		current.Size >= sendLookaheadMinBytes && current.Size <= sendLookaheadMaxBytes &&
		next.Size >= sendLookaheadMinBytes && next.Size <= sendLookaheadMaxBytes
}

type preparedSendSource struct {
	file *os.File
	info os.FileInfo
	sum  string
}

func prepareSendSource(ctx context.Context, x File) (*preparedSendSource, error) {
	return prepareSendSourceWith(ctx, x, os.Open, true)
}

func prepareSendSourceWith(ctx context.Context, x File, open func(string) (*os.File, error), strict bool) (*preparedSendSource, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, e := os.Lstat(x.Path)
	if e != nil {
		return nil, e
	}
	if !info.Mode().IsRegular() || info.Size() != x.Size || x.Digest != "" && strconv.FormatInt(info.ModTime().UnixNano(), 10) != x.Digest {
		return nil, errors.New("source changed since queueing")
	}
	f, e := open(x.Path)
	if e != nil {
		return nil, e
	}
	ready := false
	defer func() {
		if !ready {
			f.Close()
		}
	}()
	source := &preparedSendSource{file: f, info: info}
	if actual, err := f.Stat(); err != nil || !os.SameFile(info, actual) {
		return nil, errors.New("source replaced")
	}
	if strict {
		if e = source.recheck(ctx, x); e != nil {
			return nil, e
		}
	}
	h := sha256.New()
	n, e := io.Copy(h, contextReader{ctx: ctx, Reader: io.LimitReader(f, x.Size)})
	if e != nil {
		return nil, e
	}
	if n != x.Size {
		return nil, errors.New("source truncated during verification")
	}
	source.sum = hex.EncodeToString(h.Sum(nil))
	if x.ExpectedSHA256 != "" && source.sum != x.ExpectedSHA256 {
		return nil, errors.New("snapshotted bytes changed since queueing")
	}
	if strict {
		if e = source.recheck(ctx, x); e != nil {
			return nil, e
		}
	}
	ready = true
	return source, nil
}

// Revalidate both the retained descriptor and its path before hashing and
// before any HEAD/PUT. A replacement, non-regular path, changed size, mtime or
// mode during lookahead is not sent. The receiver still independently verifies
// every complete byte sequence against the precomputed SHA-256 commitment.
func (s *preparedSendSource) recheck(ctx context.Context, x File) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	actual, err := s.file.Stat()
	if err != nil {
		return err
	}
	path, err := os.Lstat(x.Path)
	if err != nil {
		return err
	}
	for _, info := range []os.FileInfo{actual, path} {
		if !os.SameFile(s.info, info) || !info.Mode().IsRegular() {
			return errors.New("source replaced")
		}
		if info.Size() != s.info.Size() || !info.ModTime().Equal(s.info.ModTime()) || info.Mode() != s.info.Mode() {
			return errors.New("source changed since verification began")
		}
	}
	return nil
}

type preparedSendResult struct {
	source *preparedSendSource
	err    error
}

func prehashSendSource(ctx context.Context, x File) <-chan preparedSendResult {
	ch := make(chan preparedSendResult, 1)
	go func() {
		source, err := prepareSendSourceWith(ctx, x, openLookaheadSource, true)
		ch <- preparedSendResult{source, err}
	}()
	return ch
}

func sendPreparedFiles(ctx context.Context, c *http.Client, p Peer, j Job, progress *transferProgress) ([]FileResult, error) {
	// A failed transfer aborts the sole worker and joins it even on route
	// fallback, cancellation or shutdown. The worker never touches transport
	// or progress; HEAD, PUT and ack still run strictly in manifest order.
	ctx, cancel := context.WithCancel(ctx)
	var next <-chan preparedSendResult
	defer func() {
		cancel()
		if next != nil {
			if result := <-next; result.source != nil {
				result.source.file.Close()
			}
		}
	}()
	outcomes := make([]FileResult, 0, len(j.Files))
	for i, x := range j.Files {
		progress.preparing()
		lookahead := i+1 < len(j.Files) && lookaheadEligible(x, j.Files[i+1])
		var result sendResult
		var err error
		if next == nil && !lookahead {
			// Keep the original serial file preparation path unchanged for
			// small/single files and unsupported platforms.
			result, err = sendFile(ctx, c, p, j, i, x, progress)
		} else {
			var source *preparedSendSource
			if next == nil {
				source, err = prepareSendSource(ctx, x)
			} else {
				prepared := <-next
				next = nil
				source, err = prepared.source, prepared.err
			}
			if err != nil {
				return nil, err
			}
			if lookahead {
				next = prehashSendSource(ctx, j.Files[i+1])
			}
			result, err = sendPreparedFile(ctx, c, p, j, i, x, source, progress)
			source.file.Close()
		}
		if err != nil {
			return nil, err
		}
		progress.acknowledge(x.Size)
		outcomes = append(outcomes, FileResult{Name: x.Name, Outcome: result.Outcome, StoredAs: result.StoredAs})
	}
	return outcomes, nil
}
