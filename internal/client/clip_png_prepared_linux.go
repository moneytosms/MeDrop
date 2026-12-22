//go:build linux && !android

package client

import (
	"os"
	"path/filepath"
)

func freezeClipboardPNG(path string, before os.FileInfo) ([]byte, error) {
	return FreezeReviewedCreateFile(filepath.Dir(path), filepath.Base(path), before.Size())
}
