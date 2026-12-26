package textsrc

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"
)

// TestDilate: each pixel is the largest within the radius, for shapes of any
// size, smaller than the radius too.
func TestDilate(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for i := range 400 {
		w, h := 1+r.IntN(70), 1+r.IntN(20)
		src := image.NewAlpha(image.Rect(0, 0, w, h))
		for j := range src.Pix {
			if r.IntN(1+i%9) == 0 {
				src.Pix[j] = uint8(r.Uint32())
			}
		}
		radius := []float64{0.3, 1, 1.5, 2, 3, 4.2, 7, 25, 90}[r.IntN(9)]
		dst, want := image.NewAlpha(src.Rect), image.NewAlpha(src.Rect)
		for y := range h {
			for x := range w {
				for sy := range h {
					for sx := range w {
						if dx, dy := sx-x, sy-y; float64(dx*dx+dy*dy) <= radius*radius {
							want.Pix[y*w+x] = max(want.Pix[y*w+x], src.Pix[sy*w+sx])
						}
					}
				}
			}
		}
		dilate(dst, src, radius, make([]uint8, 3*w))
		if !bytes.Equal(dst.Pix, want.Pix) {
			t.Fatalf("%d x %d, radius %v: not the largest within it", w, h, radius)
		}
	}
}

// TestBoxLine: each value is the mean around it, rounded, those outside 0,
// for lines longer and shorter than the box.
func TestBoxLine(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for i := range 3000 {
		n, step := 1+r.IntN(60), 1+r.IntN(3)
		radius := 1 + r.IntN(30)
		if i%50 == 0 {
			radius = 1 + r.IntN(70000)
		}
		p := make([]uint8, n*step)
		for j := range p {
			if p[j] = uint8(r.Uint32()); i%4 == 0 {
				p[j] = 255
			}
		}
		want := bytes.Clone(p)
		k := 2*radius + 1
		for x := range n {
			sum := 0
			for j := max(0, x-radius); j <= min(n-1, x+radius); j++ {
				sum += int(p[j*step])
			}
			want[x*step] = uint8((sum + k/2) / k)
		}
		boxLine(p, step, n, radius, make([]uint8, n))
		if !bytes.Equal(p, want) {
			t.Fatalf("%d values, radius %d: not the means", n, radius)
		}
	}
}
