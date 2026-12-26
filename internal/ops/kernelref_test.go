package ops

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// TestKernelRows: the rows of Pillow's filters and of its sharpness, and
// the levels blended, are the same with SIMD as without, in rows of every
// width.
func TestKernelRows(t *testing.T) {
	if !useWindowSIMD {
		t.Skip("no SIMD")
	}
	defer func() { useWindowSIMD = true }()
	rng := rand.New(rand.NewPCG(109, 110))
	for w := 3; w < 60; w++ {
		for i, f := range pillowFilters {
			s := &kernelStage{w: w, h: 9, size: f.size, chans: 3 + w%2, offset: float32(float32(f.offset) + 0.5)}
			for _, v := range f.k {
				s.k = append(s.k, float32(v)/float32(f.scale))
			}
			if i%3 == 1 {
				s.k[rng.IntN(len(s.k))] *= 1e30
			}
			if w%3 == 0 && s.chans == 3 {
				s.blend, s.f = true, []float32{0, 0.3, 1, 1.7, -2}[rng.IntN(5)]
			}
			if w < f.size {
				continue
			}
			win := noiseRows(rng, 5, w)
			row := func() []uint8 {
				d := bytes.Clone(win[2])
				if f.size == 3 {
					s.row3(d, win[2], win[1], win[3])
				} else {
					s.row5(d, win[0], win[1], win[2], win[3], win[4])
				}
				return d
			}
			useWindowSIMD = true
			got := row()
			useWindowSIMD = false
			if want := row(); !bytes.Equal(got, want) {
				t.Fatalf("filter %d, %d wide, blend %v by %v: other pixels", i, w, s.blend, s.f)
			}
		}
	}
	for _, f := range []float32{0, 1, 0.5, 1.7, -0.4, 1e9} {
		d, c := make([]uint8, 1<<16+3), make([]uint8, 1<<16+3)
		for i := range d {
			d[i], c[i] = uint8(i), uint8(i>>8)
		}
		useWindowSIMD = true
		got := bytes.Clone(d)
		blendRow(got, c, f)
		useWindowSIMD = false
		if blendRow(d, c, f); !bytes.Equal(got, d) {
			t.Errorf("blend by %v: other levels", f)
		}
	}
}

// TestMildRows: the rows of the mild sharpening are the same with SIMD as
// without.
func TestMildRows(t *testing.T) {
	if !useWindowSIMD {
		t.Skip("no SIMD")
	}
	rng := rand.New(rand.NewPCG(115, 116))
	for w := 1; w < 80; w++ {
		for round := range 8 {
			c := &conv3{w: w, nc: 3 + round%2}
			win := noiseRows(rng, 3, w)
			for _, row := range win {
				for i := range row {
					if c.nc == 3 && i&3 == 3 {
						row[i] = 255
					} else if round > 3 {
						row[i] = row[i] >> 7 * 255
					}
				}
			}
			got, want := bytes.Clone(win[1]), bytes.Clone(win[1])
			c.sharpenRow(got, win[0], win[1], win[2])
			c.sharpenPixels(want, win[0], win[1], win[2], 0, w)
			if !bytes.Equal(got, want) {
				t.Fatalf("%d wide, %d channels: other pixels", w, c.nc)
			}
		}
	}
}
