//go:build unix

package core

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// linkAcross gives the file a second name inside another root, without
// copying it. It fails across filesystems; the caller copies then.
func linkAcross(from *os.Root, fromRel string, to *os.Root, toRel string) error {
	a, err := from.Open(filepath.Dir(fromRel))
	if err != nil {
		return err
	}
	defer a.Close()
	b, err := to.Open(filepath.Dir(toRel))
	if err != nil {
		return err
	}
	defer b.Close()
	return unix.Linkat(int(a.Fd()), filepath.Base(fromRel), int(b.Fd()), filepath.Base(toRel), 0)
}
