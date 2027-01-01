package gifstream

import (
	"image/color"
	"image/color/palette"
	"math/rand"
	"testing"
)

// TestDitherCells: the entries listed for a cell of colours give the same
// index for every pixel as the walk through the whole palette, with the
// error spread and without.
func TestDitherCells(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	random := make(color.Palette, 200)
	for i := range random {
		random[i] = color.RGBA{uint8(rng.Intn(256)), uint8(rng.Intn(256)), uint8(rng.Intn(256)), 255}
	}
	// Entries that are the same colour, and a few close together.
	random[7], random[150] = random[3], random[3]
	random[90] = color.RGBA{10, 10, 10, 255}
	random[91] = color.RGBA{10, 11, 10, 255}
	grey := make(color.Palette, 64)
	for i := range grey {
		grey[i] = color.Gray{uint8(i * 4)}
	}
	const w, h = 700, 40
	for name, pal := range map[string]color.Palette{"plan9": palette.Plan9, "plan9 100": palette.Plan9[:100], "web": palette.WebSafe, "random": random, "grey": grey} {
		for _, plain := range []bool{false, true} {
			px := make([]uint32, 3*w*h)
			for i := range px {
				switch i / (3 * w) % 4 {
				case 0: // any level
					px[i] = uint32(rng.Intn(256)) * 0x101
				case 1: // smooth
					px[i] = uint32((i/3%w)*255/w) * 0x101
				case 2: // the palette's own colours and their neighbours
					r, g, b, _ := pal[rng.Intn(len(pal))].RGBA()
					px[i] = uint32(min(max(int([3]uint32{r, g, b}[i%3])+rng.Intn(1025)-512, 0), 0xffff))
				default: // the ends
					px[i] = [4]uint32{0, 0xffff, 0x8000, 0x7fff}[rng.Intn(4)]
				}
			}
			at := func(x, y int) (r, g, b, a uint32) {
				i := 3 * (y*w + x)
				return px[i], px[i+1], px[i+2], 0xffff
			}
			fast, slow := newDitherer(pal, w, true), newDitherer(pal, w, false)
			if fast.cells == nil {
				t.Fatalf("%s: no cells", name)
			}
			fast.plain, slow.plain = plain, plain
			a, b := make([]byte, w), make([]byte, w)
			for y := 0; y < h; y++ {
				fast.row(at, 0, y, a)
				slow.row(at, 0, y, b)
				for x := range a {
					if a[x] != b[x] {
						t.Fatalf("%s, plain %v: pixel %d of row %d is %d, the whole palette gives %d", name, plain, x, y, a[x], b[x])
					}
				}
			}
			if len(fast.cand) > cellBytes-4<<15 {
				t.Errorf("%s: the lists take %d bytes", name, len(fast.cand))
			}
		}
	}
}
