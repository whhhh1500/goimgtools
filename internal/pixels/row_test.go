package pixels

import (
	"image"
	"image/color"
	"math/rand"
	"testing"
)

// TestRows: RowNRGBA and RowGrey give what the pixels' colours convert to
// one at a time, for every kind of strip and from any column.
func TestRows(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	fill := func(b []uint8) {
		for i := range b {
			b[i] = uint8(rng.Intn(256))
		}
	}
	r := image.Rect(3, 5, 3+67, 5+9)
	var imgs []image.Image
	nrgba := image.NewNRGBA(r)
	fill(nrgba.Pix)
	rgba := image.NewRGBA(r)
	for i := 0; i < len(rgba.Pix); i += 4 {
		a := [4]int{255, 0, rng.Intn(256), rng.Intn(256)}[rng.Intn(4)]
		rgba.Pix[i], rgba.Pix[i+1], rgba.Pix[i+2], rgba.Pix[i+3] = uint8(rng.Intn(a+1)), uint8(rng.Intn(a+1)), uint8(rng.Intn(a+1)), uint8(a)
	}
	gray := image.NewGray(r)
	fill(gray.Pix)
	gray16 := image.NewGray16(r)
	fill(gray16.Pix)
	pal := image.NewPaletted(r, color.Palette{color.NRGBA{1, 2, 3, 255}, color.NRGBA{200, 100, 50, 128}, color.RGBA{}, color.Gray{77}, color.NRGBA{255, 255, 255, 1}})
	for i := range pal.Pix {
		pal.Pix[i] = uint8(rng.Intn(len(pal.Palette)))
	}
	imgs = append(imgs, nrgba, rgba, gray, gray16, pal)
	for _, ratio := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411} {
		y := image.NewYCbCr(r, ratio)
		fill(y.Y)
		fill(y.Cb)
		fill(y.Cr)
		ya := image.NewNYCbCrA(r, ratio)
		fill(ya.Y)
		fill(ya.Cb)
		fill(ya.Cr)
		fill(ya.A)
		imgs = append(imgs, y, ya)
	}
	for _, m := range imgs {
		for _, x0 := range []int{r.Min.X, r.Min.X + 1, r.Min.X + 2, r.Min.X + 30} {
			w := r.Max.X - x0
			got, grey := make([]uint8, 4*w), make([]uint8, w)
			for y := r.Min.Y; y < r.Max.Y; y++ {
				RowNRGBA(got, m, x0, y, w)
				RowGrey(grey, m, x0, y, w)
				for x := 0; x < w; x++ {
					c := m.At(x0+x, y)
					n := color.NRGBAModel.Convert(c).(color.NRGBA)
					if g := [4]uint8(got[4*x : 4*x+4]); g != [4]uint8{n.R, n.G, n.B, n.A} {
						t.Fatalf("%T from %d: pixel %d of row %d is %v, want %v", m, x0, x, y, g, n)
					}
					cr, cg, cb, _ := c.RGBA()
					if want := uint8((19595*cr + 38470*cg + 7471*cb + 1<<15) >> 24); grey[x] != want {
						t.Fatalf("%T from %d: grey %d of row %d is %d, want %d", m, x0, x, y, grey[x], want)
					}
				}
			}
		}
	}
}
