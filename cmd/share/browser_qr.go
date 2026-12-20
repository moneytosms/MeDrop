package main

import (
	"os"
	"path/filepath"

	"github.com/skip2/go-qrcode"
)

// The local image is a bearer credential. Publish it fully written with
// private permissions, and never replace an existing destination.
func saveBrowserQR(path, link string) error {
	png, err := qrcode.Encode(link, qrcode.Medium, 384)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".device-share-qr-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(png)
	if writeErr == nil {
		writeErr = tmp.Sync()
	}
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Link(tmp.Name(), path)
}
