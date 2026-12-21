package clipboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/png"
)

const (
	MaxPNGBytes     = 8 << 20
	MaxPNGDimension = 4096
	MaxPNGPixels    = 8 << 20
)

// PNGMetadata describes a verified opaque image. This does not grant access
// to a clipboard, render the image, or authorize transfer.
type PNGMetadata struct {
	Format string `json:"format"`
	Size   int    `json:"size"`
	Digest string `json:"digest"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// DescribePNG validates the encoded size and dimensions before decoding.
// maxBytes is the caller's effective policy cap (it can only be stricter than
// the hard cap). Callers must bound wire reads separately before allocating a
// payload. The original bytes, including metadata, are not transformed.
func DescribePNG(data []byte, maxBytes int) (PNGMetadata, error) {
	if maxBytes <= 0 || maxBytes > MaxPNGBytes || len(data) == 0 || len(data) > maxBytes {
		return PNGMetadata{}, errors.New("clipboard PNG exceeds the allowed byte size")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return PNGMetadata{}, errors.New("invalid clipboard PNG header")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxPNGDimension || cfg.Height > MaxPNGDimension || cfg.Width*cfg.Height > MaxPNGPixels {
		return PNGMetadata{}, errors.New("clipboard PNG exceeds the allowed dimensions")
	}
	reader := bytes.NewReader(data)
	img, err := png.Decode(reader)
	if err != nil || reader.Len() != 0 || img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
		return PNGMetadata{}, errors.New("invalid clipboard PNG data")
	}
	digest := sha256.Sum256(data)
	return PNGMetadata{
		Format: "png", Size: len(data), Digest: hex.EncodeToString(digest[:]),
		Width: cfg.Width, Height: cfg.Height,
	}, nil
}

// VerifyPNG checks that data matches the complete declared PNG description
// and obeys the receiving policy. Trust must be checked separately.
func VerifyPNG(data []byte, metadata PNGMetadata, maxBytes int) bool {
	want, err := DescribePNG(data, maxBytes)
	return err == nil && metadata == want
}
