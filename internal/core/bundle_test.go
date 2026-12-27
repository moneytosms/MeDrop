package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type bundleFixture struct {
	*tailFixture
	want map[string][]byte
}

func newBundleFixture(t *testing.T, external bool) *bundleFixture {
	t.Helper()
	f := &bundleFixture{tailFixture: newTailFixture(t, external), want: map[string][]byte{}}
	src := canonicalTempDir(t)
	f.job.Files = nil
	for i := range 20 {
		name := fmt.Sprintf("%02d.txt", i)
		f.want[name] = bytes.Repeat([]byte{byte(i)}, i*1000)
		path := filepath.Join(src, name)
		if err := os.WriteFile(path, f.want[name], 0600); err != nil {
			t.Fatal(err)
		}
		f.job.Files = append(f.job.Files, File{Path: path, Name: name, Relative: "photos/" + strconv.Itoa(i%3) + "/" + name, Size: int64(len(f.want[name]))})
	}
	return f
}

func (f *bundleFixture) sendAll() (map[int]sendResult, error) {
	files := make([]int, len(f.job.Files))
	for i := range files {
		files[i] = i
	}
	return sendBundle(context.Background(), &http.Client{Transport: f.wire}, Peer{Address: "receiver:1"}, f.job, files, newTransferProgress(f.job))
}

// wantAllBut checks the inbox and that nothing is left staged.
func (f *bundleFixture) wantAllBut(t *testing.T, missing ...string) {
	t.Helper()
	inbox := f.to.data.Inbox
	if len(inbox) != len(f.want)-len(missing) {
		t.Fatalf("inbox has %d of %d files", len(inbox), len(f.want)-len(missing))
	}
	for _, item := range inbox {
		path := item.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(f.to.dir, path)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, f.want[item.Name]) {
			t.Fatalf("%s arrived with different bytes: %v", item.Name, err)
		}
	}
	if left, _ := os.ReadDir(filepath.Join(f.to.dir, ".partial")); len(left) != 0 {
		t.Fatalf("staged files left behind: %v", left)
	}
	if f.saved != "" {
		_ = filepath.WalkDir(f.saved, func(path string, _ os.DirEntry, _ error) error {
			if strings.Contains(path, ".device-share-") {
				t.Errorf("temporary file left behind: %s", path)
			}
			return nil
		})
	}
}

func eachBundleDestination(t *testing.T, run func(*testing.T, *bundleFixture)) {
	for name, external := range map[string]bool{"inbox": false, "folder": true} {
		t.Run(name, func(t *testing.T) { run(t, newBundleFixture(t, external)) })
	}
}

func TestBundleDeliversEveryFile(t *testing.T) {
	eachBundleDestination(t, func(t *testing.T, f *bundleFixture) {
		for _, outcome := range []string{"published", "complete"} { // the second time after a lost answer
			got, err := f.sendAll()
			if err != nil || len(got) != len(f.want) {
				t.Fatalf("%d of %d files taken: %v", len(got), len(f.want), err)
			}
			for i, r := range got {
				if r.Outcome != outcome {
					t.Fatalf("file %d: %+v", i, r)
				}
			}
			f.wantAllBut(t)
		}
	})
}

// One file that is refused does not keep the others back.
func TestBundleLeavesOutARefusedFile(t *testing.T) {
	eachBundleDestination(t, func(t *testing.T, f *bundleFixture) {
		bad := f.want["07.txt"]
		f.meddle = func(r *http.Request) *http.Response {
			all, _ := io.ReadAll(r.Body)
			at := bytes.Index(all, bad)
			all[at] ^= 1
			r.Body = io.NopCloser(bytes.NewReader(all))
			return nil
		}
		got, err := f.sendAll()
		if _, taken := got[7]; err != nil || taken || len(got) != len(f.want)-1 {
			t.Fatalf("%d files taken, damaged one %v: %v", len(got), taken, err)
		}
		f.wantAllBut(t, "07.txt")
	})
}

func TestCutBundleIsAnError(t *testing.T) {
	f := newBundleFixture(t, false)
	f.meddle = func(r *http.Request) *http.Response {
		r.Body = io.NopCloser(io.LimitReader(r.Body, 50_000))
		return nil
	}
	if got, _ := f.sendAll(); len(got) != 0 {
		t.Fatalf("a cut bundle reported %d files", len(got))
	}
	f.meddle = nil
	if got, err := f.sendAll(); err != nil || len(got) != len(f.want) {
		t.Fatalf("%d files taken after a cut: %v", len(got), err)
	}
	f.wantAllBut(t)
}

func TestBundleNeedsTheSameApproval(t *testing.T) {
	f := newBundleFixture(t, false)
	f.to.data.Config.Receiving.RequireApproval = true
	got, err := f.sendAll()
	if err != nil || len(got) != 0 {
		t.Fatalf("%d files taken without approval: %v", len(got), err)
	}
	if len(f.to.data.Inbox) != 0 || len(f.to.incomingApprovals) != 0 {
		t.Fatal("a bundle was stored or asked for approval")
	}
}

func TestBundleGroups(t *testing.T) {
	job := Job{Files: []File{{Size: 1}, {Size: 1}, {Size: bundleFile + 1}, {Size: 2}}}
	for range bundleFiles {
		job.Files = append(job.Files, File{Size: 10})
	}
	for range 9 {
		job.Files = append(job.Files, File{Size: bundleFile})
	}
	seen := map[int]bool{0: true}
	for _, unit := range job.bundles() {
		var size int64
		for _, i := range unit {
			if seen[i] {
				t.Fatalf("file %d is in two units", i)
			}
			seen[i] = true
			size += job.Files[i].Size
		}
		if len(unit) > bundleFiles || len(unit) > 1 && size > bundleBytes || seen[2] && len(unit) > 1 && unit[0] == 2 {
			t.Fatalf("unit of %d files, %d bytes", len(unit), size)
		}
	}
	if len(seen) != len(job.Files) {
		t.Fatalf("%d of %d files are sent", len(seen), len(job.Files))
	}
}

func TestSweepBundlesKeepsResumableFiles(t *testing.T) {
	f := newTailFixture(t, false)
	for _, name := range []string{bundleStage + "abc", "sender-job-0"} {
		if err := os.WriteFile(filepath.Join(f.to.dir, ".partial", name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	f.to.sweepBundles()
	left, _ := os.ReadDir(filepath.Join(f.to.dir, ".partial"))
	if len(left) != 1 || left[0].Name() != "sender-job-0" {
		t.Fatalf("left %v", left)
	}
}
