package tests

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	. "github.com/whhhh1500/goimgtools"
)

// TestTurnJPEGAsItIs: a 4:2:0 JPEG with even sides that is only turned and
// written as a JPEG again is turned without its colours being converted:
// the picture is the turned one, as close as for an image with odd sides
// (which goes through RGB), and a half turn twice gives the image back.
func TestTurnJPEGAsItIs(t *testing.T) {
	pic := func(w, h int) *image.RGBA {
		m := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				n := uint8((x*5 ^ y*11) & 15)
				m.SetRGBA(x, y, color.RGBA{uint8(x*230/w) + n, uint8(y*230/h) + n, uint8((x+2*y)*230/(w+2*h)) + n, 255})
			}
		}
		return m
	}
	decode := func(b []byte) image.Image {
		m, err := decodeJPEG(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	mean := func(a, b image.Image, at func(x, y int) (int, int)) float64 {
		r := a.Bounds()
		var sum, n int
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				bx, by := at(x, y)
				r1, g1, b1, _ := a.At(x, y).RGBA()
				r2, g2, b2, _ := b.At(bx, by).RGBA()
				for _, d := range []int{int(r1>>8) - int(r2>>8), int(g1>>8) - int(g2>>8), int(b1>>8) - int(b2>>8)} {
					sum += max(d, -d)
					n++
				}
			}
		}
		return float64(sum) / float64(n)
	}
	for _, size := range [][2]int{{320, 208}, {322, 198}, {321, 200}, {320, 199}} {
		w, h := size[0], size[1]
		in := jpegBytes(pic(w, h), 95)
		src := decode(in)
		hi := JPEGOptions{Quality: 98}
		for name, c := range map[string]struct {
			do func(*Image) *Image
			at func(x, y int) (int, int) // where a pixel of the result was in the image
			dw int
		}{
			"quarter turn": {func(m *Image) *Image { return m.Rotate(90) }, func(x, y int) (int, int) { return y, h - 1 - x }, h},
			"half turn":    {func(m *Image) *Image { return m.Rotate(180) }, func(x, y int) (int, int) { return w - 1 - x, h - 1 - y }, w},
			"flip":         {func(m *Image) *Image { return m.Flip() }, func(x, y int) (int, int) { return x, h - 1 - y }, w},
			"flop":         {func(m *Image) *Image { return m.Flop() }, func(x, y int) (int, int) { return w - 1 - x, y }, w},
		} {
			for _, threads := range []int{1, 3} {
				out, err := c.do(FromBytes(in).Threads(threads)).JPEG(hi).ToBytes()
				if err != nil {
					t.Fatalf("%v %s: %v", size, name, err)
				}
				got := decode(out)
				if got.Bounds().Dx() != c.dw {
					t.Fatalf("%v %s: result %v", size, name, got.Bounds())
				}
				if d := mean(got, src, c.at); d > 1.2 {
					t.Errorf("%v %s on %d threads: %.2f levels from the image turned, on average", size, name, threads, d)
				}
			}
		}
		// Two half turns, each written at the quality of the file: where the
		// sides are whole blocks of 16 the blocks are the file's own,
		// mirrored, and what comes back is the image (a conversion to RGB
		// and back each time would leave it a fraction of a level off).
		if w%16 == 0 && h%16 == 0 {
			same := JPEGOptions{Quality: 95}
			once := must(FromBytes(in).Rotate(180).JPEG(same).ToBytes())
			back := decode(must(FromBytes(once).Rotate(180).JPEG(same).ToBytes()))
			if d := mean(back, src, func(x, y int) (int, int) { return x, y }); d > 0.1 {
				t.Errorf("%v: two half turns are %.3f levels from the image", size, d)
			}
		}
	}
}
