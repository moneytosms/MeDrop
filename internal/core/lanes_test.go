package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	satomic "sync/atomic"
	"testing"
	"time"
)

func lanesFixture(t *testing.T, external bool) *tailFixture {
	f := newTailFixture(t, external)
	f.wire.lanes = true
	f.to.inbound = make(chan struct{}, inboundSlots)
	return f
}

func eachLaneDestination(t *testing.T, run func(*testing.T, *tailFixture)) {
	for name, external := range map[string]bool{"inbox": false, "folder": true} {
		t.Run(name, func(t *testing.T) { run(t, lanesFixture(t, external)) })
	}
}

func TestLargeFileTravelsInLanes(t *testing.T) {
	eachLaneDestination(t, func(t *testing.T, f *tailFixture) {
		var mains, sides satomic.Int32
		f.meddle = func(r *http.Request) *http.Response {
			switch r.Header.Get(laneHeader) {
			case "main":
				mains.Add(1)
			case "side":
				sides.Add(1)
			}
			return nil
		}
		if _, err := f.send(); err != nil {
			t.Fatal(err)
		}
		f.wantReceived(t, 1)
		if mains.Load() != 1 || sides.Load() != laneCount-1 {
			t.Fatalf("%d main and %d side lanes", mains.Load(), sides.Load())
		}
		if len(f.to.lanes) != 0 || len(f.to.active) != 0 {
			t.Fatal("the transfer is still open")
		}
	})
}

// Whichever lane breaks, what is kept is the start of the file, and the next
// attempt only sends the rest.
func TestCutLaneResumes(t *testing.T) {
	for _, cut := range []string{"main", "side"} {
		t.Run(cut, func(t *testing.T) {
			eachLaneDestination(t, func(t *testing.T, f *tailFixture) {
				var broken sync.Once
				gone := make(chan struct{})
				f.meddle = func(r *http.Request) *http.Response {
					switch lane := r.Header.Get(laneHeader); {
					case lane == cut:
						// The first part of a block arrives, and then nothing.
						r.Body = io.NopCloser(io.MultiReader(io.LimitReader(r.Body, laneBlock/2), whenRead(func() { broken.Do(func() { close(gone) }) })))
					case lane == "main":
						// Leave some of the file to the lane that breaks.
						r.Body = io.NopCloser(io.MultiReader(io.LimitReader(r.Body, laneHead+laneBlock), whenRead(func() { <-gone }), r.Body))
					}
					return nil
				}
				if _, err := f.send(); err == nil {
					t.Fatal("a cut lane counted as sent")
				}
				f.wantReceived(t, 0)
				kept, err := os.ReadFile(filepath.Join(f.to.dir, ".partial", f.key()))
				if err != nil || !bytes.HasPrefix(f.content, kept) {
					t.Fatalf("%d staged bytes are not the start of the file: %v", len(kept), err)
				}
				var resumed satomic.Value
				f.meddle = func(r *http.Request) *http.Response {
					if r.Method == http.MethodPut {
						resumed.Store(r.Header.Get("X-Offset"))
					}
					return nil
				}
				if _, err := f.send(); err != nil {
					t.Fatal(err)
				}
				if resumed.Load() != strconv.Itoa(len(kept)) {
					t.Fatalf("resumed at %v with %d bytes kept", resumed.Load(), len(kept))
				}
				f.wantReceived(t, 1)
			})
		})
	}
}

func TestLanesRejectDamagedContent(t *testing.T) {
	for name, at := range map[string]int{"content": laneHead + 100, "offset": 7} {
		t.Run(name, func(t *testing.T) {
			eachLaneDestination(t, func(t *testing.T, f *tailFixture) {
				f.meddle = func(r *http.Request) *http.Response {
					if r.Header.Get(laneHeader) == "main" {
						start := make([]byte, at+1)
						if _, err := io.ReadFull(r.Body, start); err != nil {
							t.Error(err)
						}
						start[at] ^= 1
						r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(start), r.Body))
					}
					return nil
				}
				if _, err := f.send(); err == nil {
					t.Fatal("damaged content counted as sent")
				}
				f.wantReceived(t, 0)
				f.meddle = nil
				if _, err := f.send(); err != nil {
					t.Fatal(err)
				}
				f.wantReceived(t, 1)
			})
		})
	}
}

func TestRefusedSideLanesCostNothing(t *testing.T) {
	f := lanesFixture(t, false)
	f.meddle = func(r *http.Request) *http.Response {
		if r.Header.Get(laneHeader) == "side" {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: http.NoBody}
		}
		return nil
	}
	if _, err := f.send(); err != nil {
		t.Fatal(err)
	}
	f.wantReceived(t, 1)
}

func TestSourceChangedWhileSendingInLanes(t *testing.T) {
	f := lanesFixture(t, false)
	f.meddle = func(r *http.Request) *http.Response {
		if r.Header.Get(laneHeader) == "main" {
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(f.job.Files[0].Path, later, later); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	if _, err := f.send(); err == nil {
		t.Fatal("a file that changed was sent")
	}
	f.wantReceived(t, 0)
}

func TestLaneJoinRefusesOddBlocks(t *testing.T) {
	const total = 3*laneBlock + 5
	block := func(offset int64, n int) []byte {
		b := make([]byte, laneHead, laneHead+n)
		binary.BigEndian.PutUint64(b, uint64(offset))
		binary.BigEndian.PutUint32(b[8:], uint32(n))
		return append(b, make([]byte, n)...)
	}
	for name, body := range map[string][]byte{
		"part of a block":    block(0, 1),
		"off the grid":       block(1, laneBlock),
		"negative":           block(-laneBlock, laneBlock),
		"past the end":       block(4*laneBlock, 5),
		"too long at end":    block(3*laneBlock, laneBlock),
		"digest from a side": block(total, sha256.Size),
		"twice":              append(block(0, laneBlock), block(0, laneBlock)...),
	} {
		l := newLaneJoin(0, total)
		if err := l.take(bytes.NewReader(body), false); err != errLaneData {
			t.Errorf("%s: %v", name, err)
		}
	}
	l := newLaneJoin(0, total)
	l.leave(l.take(bytes.NewReader(block(laneBlock, laneBlock)), false))
	if n, err := io.Copy(io.Discard, l); n != 0 || err != io.ErrUnexpectedEOF {
		t.Fatalf("a missing block gave %d bytes, %v", n, err)
	}
}

func TestLanesBetweenDevices(t *testing.T) {
	a, b := startDaemonPair(t)
	content := bytes.Repeat([]byte("lanes over real connections "), 2<<20)
	src := filepath.Join(canonicalTempDir(t), "film.mov")
	if err := os.WriteFile(src, content, 0600); err != nil {
		t.Fatal(err)
	}
	var job Job
	decodeJob(t, post(t, a, "/v1/send", map[string]any{"peer": "B", "kind": "file", "paths": []string{src}}, 202), &job)
	waitQueueState(t, a, job.ID, func(j Job) bool {
		if j.Attempts > 0 {
			t.Fatal(j.Error)
		}
		return j.Status == "complete"
	})
	item := controlJSON[[]Item](t, b, "/v1/inbox")[0]
	got, err := os.ReadFile(filepath.Join(b.dir, item.Path))
	if err != nil || !bytes.Equal(got, content) || item.Digest != fingerprint(content) {
		t.Fatalf("received something else: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(b.dir, ".partial")); len(left) != 0 {
		t.Fatalf("staged files left behind: %v", left)
	}
}

// whenRead calls the function once the reader before it is used up.
type whenRead func()

func (f whenRead) Read([]byte) (int, error) {
	f()
	return 0, io.EOF
}

// key names the staged copy of the only file.
func (f *tailFixture) key() string {
	return strings.Join([]string{fingerprint(f.cert), f.job.ID, "0"}, "-")
}
