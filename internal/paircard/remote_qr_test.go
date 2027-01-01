package paircard

import (
	"bytes"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestRemoteOfferPNGEncodesCanonicalCard(t *testing.T) {
	offer := RemoteOfferCard{
		Identity:     Card{Name: "Fixture", Address: "192.168.1.12:9876", Fingerprint: strings.Repeat("a", 64)},
		ClaimAddress: "192.168.1.12:9877", Code: "ABCDE-FG234", ExpiresAt: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC),
	}
	imageBytes, err := RemoteOfferPNG(offer)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(imageBytes))
	if err != nil || cfg.Width > qrMaxSize || cfg.Width != cfg.Height {
		t.Fatal("not the expected bounded QR PNG")
	}
	offer.ClaimAddress = "8.8.8.8:9877"
	if _, err := RemoteOfferPNG(offer); err == nil {
		t.Fatal("unsupported public claim address encoded")
	}
}
