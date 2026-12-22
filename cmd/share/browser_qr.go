package main

import (
	"deviceshare/internal/client"
	"github.com/skip2/go-qrcode"
)

func saveBrowserQR(path, link string) error {
	png, err := qrcode.Encode(link, qrcode.Medium, 384)
	if err != nil {
		return err
	}
	return savePrivateQRPNG(path, png)
}

// The local image is a bearer credential. Publish it fully written with
// private permissions, and never replace an existing destination.
func savePrivateQRPNG(path string, png []byte) error { return client.SavePrivateQRPNG(path, png) }
