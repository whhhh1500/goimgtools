package pipeline

import (
	"image"
	"image/color"
	"math/rand/v2"
	"testing"
)

// TestMapDeep: pixels of 16 bits a sample come to the function as
// color.NRGBAModel converts them, and those of a source that says it is
// opaque as the high bytes of what RGBA gives.
func TestMapDeep(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	rect := image.Rect(-2, 3, 95, 40)
	c, g := image.NewRGBA64(rect), image.NewGray16(rect)
	for i := range c.Pix {
		c.Pix[i] = uint8(r.Uint32())
	}
	for i := range g.Pix {
		g.Pix[i] = uint8(r.Uint32())
	}
	for i := 0; i < len(c.Pix); i += 8 {
		switch r.IntN(4) {
		case 0:
			c.Pix[i+6], c.Pix[i+7] = 0, 0
		case 1:
			c.Pix[i+6], c.Pix[i+7] = 255, 255
		case 2:
			c.Pix[i+6] = 0
		}
	}
	part := image.Rect(4, 5, 60, 33)
	env := NewEnv(4<<20, t.TempDir())
	for _, m := range []image.Image{c, g, c.SubImage(part), g.SubImage(part)} {
		for _, opaque := range []bool{false, true} {
			src := FromImage(m, env)
			if opaque {
				src = grayOpaque{src}
			}
			out, err := Collect(Map(src, func(*image.NRGBA) error { return nil }))
			if err != nil {
				t.Fatal(err)
			}
			b := m.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					want := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
					if opaque {
						r, g, b, a := m.At(x, y).RGBA()
						want = color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
					}
					if got := out.(*image.NRGBA).NRGBAAt(x, y); got != want {
						t.Fatalf("%T, opaque %v, at %d, %d: %v, want %v", m, opaque, x, y, got, want)
					}
				}
			}
		}
	}
}
