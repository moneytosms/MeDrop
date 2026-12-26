package main

// Windows keeps pictures as device independent bitmaps. These convert them,
// and sit apart from the Windows calls so that any system can test them.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

const (
	dibHeader     = 40
	dibMaxSide    = 16384
	dibMaxPixels  = 40 << 20
	dibPlain      = 0
	dibBitfields  = 3
	dibMaxPalette = 256
)

var errDIB = errors.New("unsupported bitmap")

// dibToPNG reads a 24 or 32 bit CF_DIB.
func dibToPNG(b []byte) ([]byte, error) {
	if len(b) < dibHeader {
		return nil, errDIB
	}
	le := binary.LittleEndian
	header := int(le.Uint32(b))
	w, h := int(int32(le.Uint32(b[4:]))), int(int32(le.Uint32(b[8:])))
	bits, packing, used := int(le.Uint16(b[14:])), le.Uint32(b[16:]), int(le.Uint32(b[32:]))
	topDown := h < 0
	if topDown {
		h = -h
	}
	if header < dibHeader || header > len(b) || w < 1 || h < 1 || w > dibMaxSide || h > dibMaxSide || w*h > dibMaxPixels ||
		(bits != 24 && bits != 32) || (packing != dibPlain && (packing != dibBitfields || bits != 32)) || used < 0 || used > dibMaxPalette {
		return nil, errDIB
	}
	start := header + 4*used
	if packing == dibBitfields {
		masks := dibHeader // inside the newer, larger headers
		if header == dibHeader {
			start += 12
		}
		if len(b) < masks+12 || le.Uint32(b[masks:]) != 0x00ff0000 || le.Uint32(b[masks+4:]) != 0x0000ff00 || le.Uint32(b[masks+8:]) != 0x000000ff {
			return nil, errDIB
		}
	}
	stride := (w*bits + 31) / 32 * 4
	if start > len(b) || len(b)-start < stride*h {
		return nil, errDIB
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	anyAlpha := false
	for y := range h {
		row := b[start+stride*y:]
		if !topDown {
			row = b[start+stride*(h-1-y):]
		}
		for x := range w {
			p := row[x*bits/8:]
			c := color.NRGBA{R: p[2], G: p[1], B: p[0], A: 255}
			if bits == 32 {
				c.A = p[3]
				anyAlpha = anyAlpha || c.A != 0
			}
			img.SetNRGBA(x, y, c)
		}
	}
	// Most programs leave the fourth byte empty rather than meaning "clear".
	if bits == 32 && !anyAlpha {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// pngToDIB makes the bitmap older programs paste. It has no transparency, so
// clear areas become white.
func pngToDIB(raw []byte) ([]byte, error) {
	c, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil || c.Width < 1 || c.Height < 1 || c.Width > dibMaxSide || c.Height > dibMaxSide || c.Width*c.Height > dibMaxPixels {
		return nil, errDIB
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	w, h := c.Width, c.Height
	flat := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), src, src.Bounds().Min, draw.Over)
	out := make([]byte, dibHeader+4*w*h)
	le := binary.LittleEndian
	le.PutUint32(out, dibHeader)
	le.PutUint32(out[4:], uint32(w))
	le.PutUint32(out[8:], uint32(h))
	le.PutUint16(out[12:], 1)
	le.PutUint16(out[14:], 32)
	le.PutUint32(out[20:], uint32(4*w*h))
	for y := range h {
		row := out[dibHeader+4*w*(h-1-y):]
		for x := range w {
			p := flat.RGBAAt(x, y)
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = p.B, p.G, p.R, 255
		}
	}
	return out, nil
}
