package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
)

var (
	dotGreen = color.NRGBA{R: 0x2E, G: 0xBD, B: 0x59, A: 0xFF}
	dotRed   = color.NRGBA{R: 0xE5, G: 0x48, B: 0x4D, A: 0xFF}
)

// withDot returns the PNG icon base with a status dot, ringed in white so it
// stands out on the icon, in the bottom-right corner.
func withDot(base []byte, dot color.Color) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(base))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	img := image.NewRGBA(b)
	draw.Draw(img, b, src, b.Min, draw.Src)

	size := float64(b.Dx())
	cx, cy := 0.79*size, 0.79*size
	r := 0.17 * size
	ring := 0.055 * size
	draw.DrawMask(img, b, image.NewUniform(color.White), image.Point{}, disc(b, cx, cy, r+ring), b.Min, draw.Over)
	draw.DrawMask(img, b, image.NewUniform(dot), image.Point{}, disc(b, cx, cy, r), b.Min, draw.Over)

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// disc is an anti-aliased circle mask.
func disc(b image.Rectangle, cx, cy, r float64) *image.Alpha {
	m := image.NewAlpha(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			d := math.Hypot(float64(x-b.Min.X)+0.5-cx, float64(y-b.Min.Y)+0.5-cy)
			cover := math.Max(0, math.Min(1, r-d+0.5))
			m.SetAlpha(x, y, color.Alpha{A: uint8(cover * 255)})
		}
	}
	return m
}
