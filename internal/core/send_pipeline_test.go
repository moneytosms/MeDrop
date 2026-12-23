package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type pipelineRoundTrip func(*http.Request) (*http.Response, error)

func (f pipelineRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func pipelineFixture(t *testing.T, name string, value byte) File {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	payload := bytes.Repeat([]byte{value}, sendLookaheadMinBytes+3)
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	return File{Path: path, Name: name, Size: info.Size(), Digest: strconv.FormatInt(info.ModTime().UnixNano(), 10), ExpectedSHA256: hex.EncodeToString(sum[:])}
}

func pipelineResponse(status int, headers http.Header) *http.Response {
	return &http.Response{StatusCode: status, Header: headers, Body: io.NopCloser(strings.NewReader(""))}
}

func TestSendPipelinePreservesManifestOrderAndProgress(t *testing.T) {
	j := Job{ID: random(), Kind: "file", Files: []File{pipelineFixture(t, "one.bin", 1), pipelineFixture(t, "two.bin", 2), pipelineFixture(t, "three.bin", 3)}}
	progress := newTransferProgress(j)
	calls := 0
	c := &http.Client{Transport: pipelineRoundTrip(func(r *http.Request) (*http.Response, error) {
		index := calls / 2
		if index >= len(j.Files) {
			t.Fatal("unexpected request")
		}
		x := j.Files[index]
		if r.URL.Path != "/peer/v1/"+j.ID+"-"+strconv.Itoa(index) || r.Header.Get("X-SHA256") != x.ExpectedSHA256 {
			t.Fatal("wrong manifest identity")
		}
		if progress.snapshot(time.Now()).AcknowledgedBytes != int64(index)*x.Size {
			t.Fatal("ack advanced early")
		}
		calls++
		if calls%2 == 1 {
			if r.Method != "HEAD" {
				t.Fatal("nonserial manifest order")
			}
			return pipelineResponse(200, http.Header{"X-Offset": []string{"0"}}), nil
		}
		if r.Method != "PUT" {
			t.Fatal("nonserial payload order")
		}
		p, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(p)
		if hex.EncodeToString(sum[:]) != x.ExpectedSHA256 || int64(len(p)) != x.Size {
			t.Fatal("payload mismatch")
		}
		return pipelineResponse(201, nil), nil
	})}
	out, err := sendPreparedFiles(t.Context(), c, Peer{Address: "127.0.0.1:12345"}, j, progress)
	if err != nil || calls != 6 || len(out) != 3 {
		t.Fatalf("results %v calls %d error %v", out, calls, err)
	}
	for i, item := range out {
		if item.Name != j.Files[i].Name || item.Outcome != "published" {
			t.Fatalf("outcome %+v", item)
		}
	}
	if snapshot := progress.snapshot(time.Now()); snapshot.AcknowledgedBytes != snapshot.TotalBytes {
		t.Fatal("incomplete acknowledgement", snapshot)
	}
}

func TestPreparedSourceRecheckRejectsChangeBeforeNetwork(t *testing.T) {
	for _, operation := range []string{"replacement", "content-and-mtime", "truncated", "cancelled"} {
		t.Run(operation, func(t *testing.T) {
			x := pipelineFixture(t, "source.bin", 3)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p, err := prepareSendSource(ctx, x)
			if err != nil {
				t.Fatal(err)
			}
			defer p.file.Close()
			switch operation {
			case "replacement":
				replacement := filepath.Join(filepath.Dir(x.Path), "replacement.bin")
				if err := os.WriteFile(replacement, bytes.Repeat([]byte{4}, int(x.Size)), 0600); err != nil {
					t.Fatal(err)
				}
				// Windows may forbid replacing a still-open descriptor.
				// Moving the destination aside is likewise OS dependent.
				if err := os.Rename(replacement, x.Path); err != nil {
					t.Skip("OS forbids replacing open file")
				}
			case "content-and-mtime":
				if err := os.WriteFile(x.Path, bytes.Repeat([]byte{4}, int(x.Size)), 0600); err != nil {
					t.Fatal(err)
				}
				changed := p.info.ModTime().Add(2 * time.Second)
				if err := os.Chtimes(x.Path, changed, changed); err != nil {
					t.Fatal(err)
				}
			case "truncated":
				if err := os.Truncate(x.Path, x.Size-1); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			_, err = sendPreparedFile(ctx, &http.Client{Transport: rejectSnapshotNetwork{t}}, Peer{}, Job{}, 0, x, p, nil)
			if err == nil {
				t.Fatal("stale or cancelled source accepted")
			}
		})
	}
}

func TestSendPipelineCancelsLookaheadOnFirstFailure(t *testing.T) {
	j := Job{ID: random(), Kind: "file", Files: []File{pipelineFixture(t, "one.bin", 1), pipelineFixture(t, "two.bin", 2)}}
	failure := errors.New("synthetic current transfer failure")
	calls := 0
	c := &http.Client{Transport: pipelineRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls != 1 || !strings.HasSuffix(r.URL.Path, "-0") {
			t.Fatal("unexpected lookahead network operation")
		}
		return nil, failure
	})}
	out, err := sendPreparedFiles(t.Context(), c, Peer{Address: "127.0.0.1:12345"}, j, newTransferProgress(j))
	if out != nil || !errors.Is(err, failure) || calls != 1 {
		t.Fatalf("out=%v err=%v calls=%d", out, err, calls)
	}
}

func TestSendPipelineRespectsCompletedItemAndResumeSuffix(t *testing.T) {
	j := Job{ID: random(), Kind: "file", Files: []File{pipelineFixture(t, "one.bin", 1), pipelineFixture(t, "two.bin", 2)}}
	progress := newTransferProgress(j)
	calls := 0
	offset := int64(123456)
	c := &http.Client{Transport: pipelineRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			if r.Method != "HEAD" || !strings.HasSuffix(r.URL.Path, "-0") {
				t.Fatal("expected first HEAD")
			}
			return pipelineResponse(200, http.Header{"X-Complete": []string{"1"}}), nil
		case 2:
			if r.Method != "HEAD" || !strings.HasSuffix(r.URL.Path, "-1") || r.Header.Get("X-SHA256") != j.Files[1].ExpectedSHA256 {
				t.Fatal("expected resumed second HEAD")
			}
			return pipelineResponse(200, http.Header{"X-Offset": []string{strconv.FormatInt(offset, 10)}}), nil
		case 3:
			if r.Method != "PUT" || !strings.HasSuffix(r.URL.Path, "-1") || r.Header.Get("X-Offset") != strconv.FormatInt(offset, 10) {
				t.Fatal("expected resumed second PUT")
			}
			data, err := io.ReadAll(r.Body)
			if err != nil || int64(len(data)) != j.Files[1].Size-offset || !bytes.Equal(data, bytes.Repeat([]byte{2}, int(j.Files[1].Size-offset))) {
				t.Fatal("incorrect resumed suffix")
			}
			return pipelineResponse(201, nil), nil
		default:
			t.Fatal("unexpected request")
			return nil, nil
		}
	})}
	out, err := sendPreparedFiles(t.Context(), c, Peer{Address: "127.0.0.1:12345"}, j, progress)
	if err != nil || calls != 3 || len(out) != 2 || out[0].Outcome != "complete" || out[1].Outcome != "published" {
		t.Fatalf("resume results %+v, calls=%d err=%v", out, calls, err)
	}
	if snapshot := progress.snapshot(time.Now()); snapshot.AcknowledgedBytes != snapshot.TotalBytes {
		t.Fatal("resumed completion was not acknowledged", snapshot)
	}
}

func TestSendLookaheadIsBounded(t *testing.T) {
	for _, size := range []int64{0, sendLookaheadMinBytes - 1, sendLookaheadMaxBytes + 1, 1 << 30} {
		medium := File{Size: sendLookaheadMinBytes}
		if lookaheadEligible(File{Size: size}, medium) || lookaheadEligible(medium, File{Size: size}) {
			t.Fatalf("ineligible speculative size %d", size)
		}
	}
	if got := lookaheadEligible(File{Size: sendLookaheadMinBytes}, File{Size: sendLookaheadMaxBytes}); got != lookaheadSupported {
		t.Fatalf("wrong bounded eligibility: %v", got)
	}
}
