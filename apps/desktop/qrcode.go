package main

import (
	"encoding/base64"
	"errors"

	"github.com/skip2/go-qrcode"
)

// maxQRCodeText is far more than the address of a page needs, and still easy to scan.
const maxQRCodeText = 1024

// QRCode draws text as a code a phone camera can read, as a base64 PNG.
func (a *App) QRCode(text string) (string, error) {
	if text == "" || len(text) > maxQRCodeText {
		return "", errors.New("that text does not fit in a code")
	}
	png, err := qrcode.Encode(text, qrcode.Medium, 512)
	if err != nil {
		return "", errors.New("could not draw the code")
	}
	return base64.StdEncoding.EncodeToString(png), nil
}
