package core

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
)

func TestCopyHashed(t *testing.T) {
	broken := errors.New("broken")
	for _, size := range []int{0, 1, copyBlock, copyBlock + 1, 20*copyBlock + 7} {
		content := bytes.Repeat([]byte("medrop!"), size/7+1)[:size]
		for name, src := range map[string]struct {
			r    io.Reader
			err  error
			keep int
		}{
			"whole": {bytes.NewReader(append(content[:size:size], "more"...)), nil, size},
			"cut":   {io.MultiReader(iotest.HalfReader(bytes.NewReader(content[:size/2])), iotest.ErrReader(broken)), broken, size / 2},
		} {
			if size == 0 && src.err != nil {
				continue
			}
			f, err := os.Create(filepath.Join(t.TempDir(), "out"))
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.New()
			n, err := copyHashed(f, h, src.r, 0, int64(size))
			f.Close()
			got, _ := os.ReadFile(f.Name())
			want := sha256.Sum256(content[:src.keep])
			if n != int64(src.keep) || !errors.Is(err, src.err) || !bytes.Equal(got, content[:src.keep]) || !bytes.Equal(h.Sum(nil), want[:]) {
				t.Errorf("%s copy of %d bytes: %d bytes, %v", name, size, n, err)
			}
		}
	}
}
