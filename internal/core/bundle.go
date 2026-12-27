package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Small files travel many to a request, which saves a round trip for each and
// lets them share disk flushes. The body of a bundle is the ordinary requests
// for its files, one after another, and the answer is their responses in the
// same order. The receiver treats each like a request of its own: every check,
// receipt and conflict rule is the same.
const (
	bundleHeader   = "X-Bundle"
	peerBundlePath = "/peer/v1/bundle"
	bundleStage    = "bundle-" // staged files that are worth nothing after a restart
	bundleFile     = 1 << 20   // larger files go alone
	bundleBytes    = 8 << 20
	bundleFiles    = 256
	// Received at once, as each is held in memory.
	bundlesHeld = 8
	// What the request lines and headers of one file may take.
	bundleRequest = 8 << 10
)

// bundles groups the files after the first into requests. Files that are too
// large, or the only one left, stay alone.
func (j Job) bundles() [][]int {
	var units [][]int
	var small []int
	var bytes int64
	flush := func() {
		if len(small) > 0 {
			units = append(units, small)
		}
		small, bytes = nil, 0
	}
	for i, x := range j.Files {
		if i == 0 {
			continue
		}
		if x.Size > bundleFile {
			units = append(units, []int{i})
			continue
		}
		if len(small) == bundleFiles || bytes+x.Size > bundleBytes {
			flush()
		}
		small = append(small, i)
		bytes += x.Size
	}
	flush()
	return units
}

// sendBundle sends the files at the given indices in one request. A file the
// receiver did not take has no result: it is then sent on its own, which finds
// out why.
func sendBundle(ctx context.Context, c *http.Client, p Peer, j Job, files []int, progress *transferProgress) (map[int]sendResult, error) {
	var body bytes.Buffer
	var payload int64
	for _, i := range files {
		x := j.Files[i]
		f, info, err := openSource(x)
		if err != nil {
			return nil, err
		}
		content := make([]byte, x.Size)
		_, err = io.ReadFull(f, content)
		f.Close()
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(content)
		sum := hex.EncodeToString(digest[:])
		if x.ExpectedSHA256 != "" && sum != x.ExpectedSHA256 {
			return nil, errors.New("snapshotted bytes changed since queueing")
		}
		j.sums.put(i, info, sum)
		req, err := fileRequest(ctx, http.MethodPut, p, j, i, info, sum, progress.total, bytes.NewReader(content))
		if err != nil {
			return nil, err
		}
		req.ContentLength = x.Size
		req.Header.Set("X-Offset", "0")
		if err = req.Write(&body); err != nil {
			return nil, err
		}
		payload += x.Size
	}
	stream := progress.streaming(contextReader{ctx: ctx, Reader: &body}, payload, 0, time.Now())
	defer progress.discard(stream)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, peerURL(p.Address, peerBundlePath), stream)
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(body.Len())
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	results := map[int]sendResult{}
	if res.StatusCode != http.StatusOK {
		return results, nil
	}
	progress.discard(stream) // counted again below, file by file
	answers := bufio.NewReader(res.Body)
	for _, i := range files {
		answer, err := http.ReadResponse(answers, nil)
		if err != nil {
			return nil, err
		}
		answer.Body.Close()
		if accepted(answer) {
			results[i] = receiverOutcome(answer, j.Files[i].Name)
			progress.acknowledge(j.Files[i].Size, nil)
		}
	}
	_, _ = io.Copy(io.Discard, answers) // so that the connection can be used again
	return results, nil
}

// bundleReply collects the response for one file of a bundle.
type bundleReply struct {
	header http.Header
	status int
}

func (b *bundleReply) Header() http.Header         { return b.header }
func (b *bundleReply) Write(p []byte) (int, error) { b.WriteHeader(http.StatusOK); return len(p), nil }
func (b *bundleReply) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

// receiveBundle holds each file in memory only until it is complete, then
// receives it next to the others, so all of them share cores and flushes.
func (d *daemon) receiveBundle(w http.ResponseWriter, r *http.Request) {
	defer d.bundles.Add(-1)
	if d.bundles.Add(1) > bundlesHeld {
		http.Error(w, "busy", 429)
		return
	}
	in := bufio.NewReader(http.MaxBytesReader(w, r.Body, bundleBytes+bundleFiles*bundleRequest))
	var replies []*bundleReply
	var all sync.WaitGroup
	invalid := false
	flush := &flushTogether{by: &d.flush, busy: 1} // this loop
	for {
		if _, err := in.Peek(1); err == io.EOF {
			break
		}
		req, err := http.ReadRequest(in)
		if err != nil || len(replies) == bundleFiles || req.Method != http.MethodPut || req.ContentLength < 0 || req.ContentLength > bundleFile {
			invalid = true
			break
		}
		content := make([]byte, req.ContentLength)
		if _, err = io.ReadFull(req.Body, content); err != nil {
			invalid = true
			break
		}
		req.Body, req.TLS = io.NopCloser(bytes.NewReader(content)), r.TLS
		reply := &bundleReply{header: http.Header{}}
		replies = append(replies, reply)
		flush.join()
		all.Go(func() {
			defer flush.leave()
			d.receiveItem(reply, req.WithContext(r.Context()), flush)
		})
	}
	flush.leave()
	all.Wait()
	if invalid {
		http.Error(w, "invalid bundle", http.StatusBadRequest)
		return
	}
	out := bufio.NewWriter(w)
	defer out.Flush()
	for _, b := range replies {
		answer := http.Response{StatusCode: b.status, ProtoMajor: 1, ProtoMinor: 1, Header: b.header, Body: http.NoBody}
		if answer.Write(out) != nil {
			return
		}
	}
}

// sweepBundles removes staged files that a stopped engine left behind.
func (d *daemon) sweepBundles() {
	entries, _ := os.ReadDir(filepath.Join(d.dir, ".partial"))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), bundleStage) {
			_ = d.root.Remove(filepath.Join(".partial", e.Name()))
		}
	}
}
