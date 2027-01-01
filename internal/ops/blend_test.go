package ops

import (
	"image"
	"math/rand"
	"testing"
)

// TestBlendTable: where overlay and image are opaque, drawBlend takes its
// result from a table; it has to be what the arithmetic gives for the
// pixel as a whole, in every mode and for every pair of levels.
func TestBlendTable(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	const w, h = 256, 256 + 96
	for mode := BlendMultiply; mode < blendModes; mode++ {
		base := image.NewRGBA(image.Rect(0, 0, w, h))
		top := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				b, s := base.Pix[base.PixOffset(x, y):], top.Pix[top.PixOffset(x, y):]
				switch {
				case y < 256:
					// Every pair of levels, in the three colours at different places.
					b[0], b[1], b[2], b[3] = uint8(x), uint8(x+85), uint8(x+170), 255
					s[0], s[1], s[2], s[3] = uint8(y), uint8(y+170), uint8(y+85), 255
				default:
					// Mixed: opaque and not, side by side.
					a := [4]uint8{255, 255, 0, uint8(rng.Intn(256))}[rng.Intn(4)]
					for c := 0; c < 3; c++ {
						b[c] = uint8(rng.Intn(int(a) + 1)) // multiplied by alpha
						s[c] = uint8(rng.Intn(256))
					}
					b[3] = a
					s[3] = [4]uint8{255, 255, 0, uint8(rng.Intn(256))}[rng.Intn(4)]
				}
			}
		}
		want := image.NewRGBA(base.Rect)
		copy(want.Pix, base.Pix)
		_, pd := porterDuff(mode, &[3]float64{}, &[3]float64{}, 0, 0)
		f := blendOf(mode)
		for i := 0; i < len(want.Pix); i += 4 {
			d, s := want.Pix[i:i+4], top.Pix[i:i+4]
			switch {
			case pd:
				porterDuffPixel(d, d, s, mode)
			case s[3] != 0:
				blendPixel(d, s, f)
			}
		}
		got := image.NewRGBA(base.Rect)
		copy(got.Pix, base.Pix)
		drawBlend(got, got, base.Rect, top, image.Point{}, mode)
		for i := range want.Pix {
			if got.Pix[i] != want.Pix[i] {
				t.Fatalf("mode %d: byte %d (x %d, y %d) is %d, want %d", mode, i, i/4%w, i/4/w, got.Pix[i], want.Pix[i])
			}
		}
	}
}
