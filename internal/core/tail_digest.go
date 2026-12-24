package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
	"os"
)

// Large files are hashed while they are sent, so the first byte leaves at
// once. The request then carries "X-Digest: tail" instead of X-SHA256, and the
// 32 raw digest bytes of the whole file follow its content. The receiver
// publishes nothing until they match what it stored.
const tailDigest = "tail"

// Below this, hashing first takes no noticeable time.
const tailDigestFrom = 16 << 20

func (j Job) usesTailDigest(x File) bool {
	return j.Kind == "file" && x.Size >= tailDigestFrom && x.ExpectedSHA256 == "" && !j.sums.mustHashFirst()
}

func wantsTailDigest(r *http.Request) bool {
	return r.Header.Get("X-Digest") == tailDigest && r.Header.Get("X-SHA256") == ""
}

// digestTail yields the digest once everything before it has been read. It
// withholds it if the source changed meanwhile, which fails the transfer.
type digestTail struct {
	hash   hash.Hash
	file   *os.File
	opened os.FileInfo
	left   func() int64
	done   func(sum string)
	tail   *bytes.Reader
}

func (t *digestTail) Read(p []byte) (int, error) {
	if t.tail == nil {
		now, err := t.file.Stat()
		if err != nil {
			return 0, err
		}
		if t.left() != 0 || now.Size() != t.opened.Size() || !now.ModTime().Equal(t.opened.ModTime()) {
			return 0, errors.New("source changed while sending")
		}
		sum := t.hash.Sum(nil)
		t.done(hex.EncodeToString(sum))
		t.tail = bytes.NewReader(sum)
	}
	return t.tail.Read(p)
}

// tailBody returns the content from offset, followed by the digest of the
// whole file. Resuming reads the part already sent once more to hash it.
func tailBody(f *os.File, info os.FileInfo, prefix io.Reader, offset int64, track func(io.Reader) io.Reader, done func(string)) (io.Reader, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	h := sha256.New()
	if n, err := io.Copy(h, prefix); err != nil {
		return nil, err
	} else if n != offset {
		return nil, errors.New("source changed while sending")
	}
	rest := &io.LimitedReader{R: f, N: info.Size() - offset}
	return io.MultiReader(track(io.TeeReader(rest, h)), &digestTail{hash: h, file: f, opened: info, left: func() int64 { return rest.N }, done: done}), nil
}
