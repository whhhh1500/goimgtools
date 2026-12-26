package resize

import (
	"image"
	"math/rand/v2"
	"testing"
)

// TestReadRowDeep: rows of 16-bit pixels are read as image.RGBA64Image
// gives them, whatever part of a larger image they are.
func TestReadRowDeep(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	rect := image.Rect(-3, 2, 60, 9)
	c, n, g := image.NewRGBA64(rect), image.NewNRGBA64(rect), image.NewGray16(rect)
	for _, pix := range [][]uint8{c.Pix, n.Pix, g.Pix} {
		for i := range pix {
			pix[i] = uint8(r.Uint32())
		}
	}
	for i := 0; i < len(n.Pix); i += 8 {
		if a := r.IntN(4); a < 2 { // clear and opaque ones
			n.Pix[i+6], n.Pix[i+7] = uint8(-a), uint8(-a)
		}
	}
	part := image.Rect(1, 3, 50, 8)
	for _, m := range []image.RGBA64Image{c, n, g, c.SubImage(part).(*image.RGBA64), n.SubImage(part).(*image.NRGBA64), g.SubImage(part).(*image.Gray16)} {
		b := m.Bounds()
		out, grey := make([][4]float64, b.Dx()), make([]float64, b.Dx())
		for y := b.Min.Y; y < b.Max.Y; y++ {
			readRow(m, y, out)
			readRowGray(m, y, grey)
			for x := range out {
				p := m.RGBA64At(b.Min.X+x, y)
				if want := [4]float64{float64(p.R), float64(p.G), float64(p.B), float64(p.A)}; out[x] != want || grey[x] != want[0] {
					t.Fatalf("%T at %d, %d: %v and %v, want %v", m, x, y, out[x], grey[x], want)
				}
			}
		}
	}
}
