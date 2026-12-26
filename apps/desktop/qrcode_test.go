package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

func TestQRCodeDrawsAPicture(t *testing.T) {
	for _, text := range []string{"http://10.42.0.20:51234/#key", strings.Repeat("x", maxQRCodeText)} {
		got, err := (&App{}).QRCode(text)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := base64.StdEncoding.DecodeString(got)
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if size := img.Bounds().Size(); size.X != size.Y || size.X < 256 {
			t.Fatalf("code is %v", size)
		}
	}
}

func TestQRCodeRefusesWhatDoesNotFit(t *testing.T) {
	for _, text := range []string{"", strings.Repeat("x", maxQRCodeText+1)} {
		if got, err := (&App{}).QRCode(text); err == nil || got != "" {
			t.Fatalf("%d bytes gave %d bytes, %v", len(text), len(got), err)
		}
	}
}
