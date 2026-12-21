package clipboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func fixturePNG(t testing.TB) []byte {
	t.Helper()
	var data bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(1, 1, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestDescribePNG(t *testing.T) {
	data := fixturePNG(t)
	meta, err := DescribePNG(data, len(data))
	digest := sha256.Sum256(data)
	if err != nil || meta != (PNGMetadata{"png", len(data), hex.EncodeToString(digest[:]), 3, 2}) {
		t.Fatalf("unexpected PNG description: %+v (%v)", meta, err)
	}
	if !VerifyPNG(data, meta, len(data)) || VerifyPNG(data, meta, len(data)-1) {
		t.Fatal("PNG verification ignored policy or valid payload")
	}
	bad := meta
	bad.Digest = "different"
	if VerifyPNG(data, bad, MaxPNGBytes) {
		t.Fatal("PNG verification accepted a mismatched digest")
	}
	bad = meta
	bad.Width++
	if VerifyPNG(data, bad, MaxPNGBytes) {
		t.Fatal("PNG verification accepted the wrong image dimensions")
	}
}

func TestRejectInvalidClipboardPNG(t *testing.T) {
	data := fixturePNG(t)
	dimensions := func(w, h uint32) []byte {
		out := bytes.Clone(data)
		binary.BigEndian.PutUint32(out[16:20], w)
		binary.BigEndian.PutUint32(out[20:24], h)
		binary.BigEndian.PutUint32(out[29:33], crc32.ChecksumIEEE(out[12:29]))
		return out
	}
	for name, sample := range map[string][]byte{
		"not PNG":          []byte("plain text"),
		"truncated":        data[:len(data)-1],
		"trailer":          append(bytes.Clone(data), []byte("unrelated bytes")...),
		"oversized width":  dimensions(MaxPNGDimension+1, 1),
		"oversized pixels": dimensions(MaxPNGDimension, MaxPNGDimension),
		"hard byte cap":    make([]byte, MaxPNGBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			if m, err := DescribePNG(sample, MaxPNGBytes); err == nil || m != (PNGMetadata{}) {
				t.Fatal("invalid PNG returned a description")
			}
		})
	}
	for _, cap := range []int{-1, 0, MaxPNGBytes + 1} {
		if _, err := DescribePNG(data, cap); err == nil {
			t.Fatalf("accepted invalid policy bound %d", cap)
		}
	}
}

func FuzzDescribeClipboardPNG(f *testing.F) {
	good := fixturePNG(f)
	f.Add(good)
	f.Add(good[:20])
	f.Add([]byte("not a PNG"))
	f.Fuzz(func(t *testing.T, data []byte) {
		// Keep each fuzz operation small; the unit tests cover the hard cap.
		const cap = 1024
		m, err := DescribePNG(data, cap)
		if err == nil && (m.Size != len(data) || m.Format != "png" || !VerifyPNG(data, m, cap)) {
			t.Fatal("invalid description of accepted PNG")
		}
	})
}
