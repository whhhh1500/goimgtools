package vp8enc

import (
	"math/rand/v2"
	"testing"
)

// TestSSIMSame: the SSIM of a macroblock is the sum of ssimOf over its
// windows, for noise, near copies, and blocks all black or all white.
func TestSSIMSame(t *testing.T) {
	rng := rand.New(rand.NewPCG(81, 82))
	for round := range 600 {
		var src, rec [384]uint8
		base, spread := rng.IntN(256), 1+rng.IntN(256>>(round%8))
		if round%5 == 0 {
			base, spread = []int{0, 255, 9}[round/5%3], 1
		}
		for i := range src {
			src[i] = clip1(base + rng.IntN(spread) - spread/2)
			rec[i] = clip1(int(src[i]) + rng.IntN(1+round%30) - round%30/2)
		}
		m := new(mbFilter)
		m.rec = rec
		m.measure(&src, &segment{}, 0, new(filterStats)) // sets the source's sums
		want := 0.0
		for p, pl := range mbPlanes {
			var x, xx, y, yy, xy [100]uint32
			a, b := src[pl.off:][:pl.n*pl.n], rec[pl.off:][:pl.n*pl.n]
			prod := make([]uint32, len(a))
			for _, s := range []struct {
				out  *[100]uint32
				u, v []uint8
			}{{&x, a, nil}, {&xx, a, a}, {&y, b, nil}, {&yy, b, b}, {&xy, a, b}} {
				for i := range prod {
					prod[i] = uint32(s.u[i])
					if s.v != nil {
						prod[i] *= uint32(s.v[i])
					}
				}
				winSums(prod, pl.n, s.out[:])
			}
			for i := range (pl.hi - pl.lo) * (pl.hi - pl.lo) {
				want += ssimOf(x[i], y[i], xx[i], xy[i], yy[i], windowWeights[p][i])
			}
		}
		if got := m.ssim(&src, &rec); got != want {
			t.Fatalf("round %d: %v, want %v", round, got, want)
		}
	}
}

// ssimOf is libwebp's SSIMCalculation: the SSIM of a window from its
// weighted sums and its total weight n.
func ssimOf(xm, ym, xxm, xym, yym, n uint32) float64 {
	w2 := uint64(n) * uint64(n)
	c1, c2, c3 := 20*w2, 60*w2, 64*w2
	xmxm, ymym := uint64(xm)*uint64(xm), uint64(ym)*uint64(ym)
	if xmxm+ymym < c3 {
		return 1 // too dark to matter
	}
	xmym := int64(xm) * int64(ym)
	sxy := int64(xym)*int64(n) - xmym
	sxx := uint64(xxm)*uint64(n) - xmxm
	syy := uint64(yym)*uint64(n) - ymym
	numS := (2*uint64(max(sxy, 0)) + c2) >> 8
	denS := (sxx + syy + c2) >> 8
	fnum := (2*uint64(xmym) + c1) * numS
	fden := (xmxm + ymym + c1) * denS
	return float64(fnum) / float64(fden)
}
