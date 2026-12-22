package client

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

// SavePrivateQRPNG publishes a complete local credential image with private
// permissions (where supported) and without replacing an existing destination.
func SavePrivateQRPNG(path string, png []byte) error {
	_, base := filepath.Split(path)
	if !filepath.IsLocal(base) || base == "." {
		return errors.New("expected a destination filename")
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	name := ".device-share-qr-" + rand.Text()
	tmp, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer dir.Remove(name)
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
	return dir.Link(name, base)
}
