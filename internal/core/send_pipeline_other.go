//go:build !linux && !darwin && !android && !freebsd && !openbsd && !netbsd && !dragonfly

package core

import (
	"errors"
	"os"
)

// The ordinary serial path is retained on platforms without this descriptor
// opener; do not speculate with an open that can block on a substituted file.
const lookaheadSupported = false

func openLookaheadSource(string) (*os.File, error) {
	return nil, errors.New("source lookahead unavailable")
}
