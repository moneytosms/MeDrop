package paircard

import (
	"bytes"
	"image"
	"image/color"
	"image/png"

	"github.com/skip2/go-qrcode"
)

const qrCanvasSize = 384

// Keep whole QR modules on an integer pixel grid. The fixed-size resampling
// from go-qrcode can vary module widths by a pixel, causing some otherwise
// valid symbols to fail ZXing decoding. Preserve the 384px canvas and the
// symbol's required white quiet zone, adding any spare margin outside it.
func alignedQRPNG(content string) ([]byte, error) {
	q, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	modules := q.Bitmap()
	// A QR symbol including its quiet zone is at most 185 modules square.
	scale := qrCanvasSize / len(modules)
	margin := (qrCanvasSize - len(modules)*scale) / 2
	img := image.NewPaletted(image.Rect(0, 0, qrCanvasSize, qrCanvasSize), color.Palette{color.White, color.Black})
	for y, row := range modules {
		for x, dark := range row {
			if !dark {
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetColorIndex(margin+x*scale+dx, margin+y*scale+dy, 1)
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
