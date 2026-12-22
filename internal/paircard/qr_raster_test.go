package paircard

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"

	"github.com/skip2/go-qrcode"
)

func TestQRPNGWholeModulesAndQuietZone(t *testing.T) {
	for _, content := range []string{"deviceshare://pair?addr=127.0.0.1%3A38751&name=QR+fixture&sha256=4dc120c54040951b9535a9333839cb757588b5eb8118dea65980fcfaac71833f&v=1", "deviceshare://pair?addr=192.168.1.22%3A9876&claim_addr=192.168.1.22%3A9877&code=ABCDE-FG234&exp=1797927091&name=Synthetic+private+QR&sha256=a2c297a254e4aa396ca28c36f519ae574fd08d5837b91d706d5af397b4648311&v=3"} {
		q, e := qrcode.New(content, qrcode.Medium)
		if e != nil {
			t.Fatal(e)
		}
		matrix := q.Bitmap()
		scale := qrCanvasSize / len(matrix)
		offset := (qrCanvasSize - len(matrix)*scale) / 2
		raw, e := alignedQRPNG(content)
		if e != nil {
			t.Fatal(e)
		}
		img, e := png.Decode(bytes.NewReader(raw))
		if e != nil || img.Bounds().Dx() != qrCanvasSize || img.Bounds().Dy() != qrCanvasSize {
			t.Fatal("bounded QR canvas", e)
		}
		for y := 0; y < qrCanvasSize; y++ {
			for x := 0; x < qrCanvasSize; x++ {
				want := color.White
				if x >= offset && y >= offset && x < offset+len(matrix)*scale && y < offset+len(matrix)*scale && matrix[(y-offset)/scale][(x-offset)/scale] {
					want = color.Black
				}
				r, g, b, a := img.At(x, y).RGBA()
				wr, wg, wb, wa := want.RGBA()
				if r != wr || g != wg || b != wb || a != wa {
					t.Fatalf("uneven raster/padding at (%d,%d)", x, y)
				}
			}
		}
	}
}
