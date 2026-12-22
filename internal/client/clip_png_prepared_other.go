//go:build !linux && !windows && !darwin && !android && !freebsd && !openbsd && !netbsd && !dragonfly

package client

import "os"

func freezeClipboardPNG(path string, before os.FileInfo) ([]byte, error) { return nil, errPreparedPNG }
