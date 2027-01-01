package paircard

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	"github.com/skip2/go-qrcode"
)

// qrMaxSize is the largest side of the picture.
const qrMaxSize = 768

// Keep whole QR modules on an integer pixel grid. The fixed-size resampling
// from go-qrcode can vary module widths by a pixel, causing some otherwise
// valid symbols to fail ZXing decoding. The picture is the symbol and its white
// quiet zone and nothing else, so an app can draw the squares as large as fits.
// A screen is clean, so the lowest error correction, with fewer and larger
// squares, reads from further away.
func alignedQRPNG(content string) ([]byte, error) {
	q, err := qrcode.New(content, qrcode.Low)
	if err != nil {
		return nil, err
	}
	modules := q.Bitmap()
	// A QR symbol including its quiet zone is at most 185 modules square.
	scale := qrMaxSize / len(modules)
	size := len(modules) * scale
	img := image.NewPaletted(image.Rect(0, 0, size, size), color.Palette{color.White, color.Black})
	for y, row := range modules {
		for x, dark := range row {
			if !dark {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetColorIndex(x*scale+dx, y*scale+dy, 1)
				}
			}
		}
	}
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression}
	if err := encoder.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
