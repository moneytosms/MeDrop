//go:build !windows && !darwin

package client

import "errors"

func preflightNativeClipboardWriter() (ClipboardTextWriter, error) {
	return nil, errors.New("clipboard copy unavailable on this platform")
}
