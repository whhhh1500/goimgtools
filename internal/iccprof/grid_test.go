package iccprof

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestGridSame: a row taken through a grid is each of its pixels
// interpolated in it, tetrahedrally as LittleCMS does it (tetra), whichever
// of the three values is the furthest between its points and where they are
// equal, for four inks and for RGB, alpha kept.
func TestGridSame(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, in := range []int{4, 3} {
		g := gridPoints(in)
		n := 3
		for range in {
			n *= g
		}
		gr := &lutGrid{in: in, val: make([]float32, n+1)}
		val, grid := make([]float64, n), []int{g, g, g, g}[:in]
		for i := range val {
			switch r.IntN(8) {
			case 0:
				gr.val[i] = 0
			case 1:
				gr.val[i] = 255
			case 2:
				gr.val[i] = float32(r.IntN(511)) / 2
			default:
				gr.val[i] = r.Float32() * 255
			}
			val[i] = float64(gr.val[i])
		}
		gr.val[n] = float32(math.NaN())
		gr.setAxes(g)
		tr := &Transform{grid: gr}
		pix := make([]uint8, 4*200000)
		for i := range pix {
			if pix[i] = uint8(r.Uint32()); i%3 == 0 {
				pix[i] = []uint8{0, 255, 51, 102, 254, 1}[r.IntN(6)]
			}
			if i >= 4 && i%16 >= 8 && i%16 < 12 {
				pix[i] = pix[i-4] // the pixel before again
			}
			if k := i % 4; k > 0 && r.IntN(5) == 0 {
				pix[i] = pix[i-1]
			}
		}
		want := make([]uint8, len(pix))
		for i := 0; i < len(pix); i += 4 {
			var v [4]float64
			for k := range in {
				v[k] = float64(pix[i+k]) / 255
			}
			var o [3]float64
			interp(val, grid, v[:in], o[:])
			for k := range o {
				want[i+k] = uint8(max(0, min(255, math.Round(o[k]))))
			}
			want[i+3] = 255
			if in == 3 {
				if want[i+3] = pix[i+3]; pix[i+3] == 0 {
					copy(want[i:], pix[i:i+3])
				}
			}
		}
		for _, simd := range []bool{false, useSIMD} {
			defer func(old bool) { useSIMD = old }(useSIMD)
			useSIMD = simd
			got := make([]uint8, len(pix))
			for i := 0; i < len(pix); {
				k := min(4*(1+r.IntN(200)), len(pix)-i)
				if in == 3 {
					copy(got[i:i+k], pix[i:])
					tr.ConvertRow(got[i : i+k])
				} else {
					tr.ConvertCMYKRow(got[i:i+k], pix[i:i+k])
				}
				i += k
			}
			for i := 0; i < len(pix); i += 4 {
				if [4]uint8(got[i:]) != [4]uint8(want[i:]) {
					t.Fatalf("%d values, SIMD %v: pixel %v gives %v, want %v", in, simd, pix[i:i+4], got[i:i+4], want[i:i+4])
				}
			}
		}
	}
}
