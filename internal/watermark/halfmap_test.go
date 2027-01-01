package watermark

import (
	"math"
	"math/rand/v2"
	"sync"
	"testing"
)

// fullMaps is what prepareOf and searched made before they kept half of the
// spectrum: the three maps, whole.
func fullMaps(y []float64, w, h int) (mag, magMax, magBox []float32) {
	hp, wp := pow2(h), pow2(w)
	var mean float64
	for _, v := range y {
		mean += v
	}
	mean /= float64(w * h)
	ty, tx := tukey(h), tukey(w)
	a := make([]complex64, hp*wp)
	for j := range h {
		for i := range w {
			a[j*wp+i] = complex(float32(float64((y[j*w+i]-mean)*ty[j])*tx[i]), 0)
		}
	}
	fft2(a, hp, wp, false)
	mag = make([]float32, len(a))
	for i, v := range a {
		re, im := real(v), imag(v)
		mag[i] = float32(math.Sqrt(float64(float32(re*re) + float32(im*im))))
	}
	sm := boxWrap(mag, wp, hp, whitenRadius)
	for i := range mag {
		mag[i] /= sm[i] + 1e-9
	}
	mag[0] = 0
	if m := float32(median(mag)); m > 0 {
		for i := range mag {
			mag[i] /= m
		}
	}
	return mag, maxWrap3(mag, wp, hp), boxWrap3(mag, wp, hp)
}

// goParallel runs each fn(i) in a goroutine of its own.
func goParallel(n int, fn func(i int)) {
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { fn(i) })
	}
	wg.Wait()
}

// TestHalfMaps: the half maps hold what the whole ones do, at every place,
// but for the last bit or two where the running sums of the whole ones went
// the other way.
func TestHalfMaps(t *testing.T) {
	eachWay(t, func(t *testing.T) {
		rng := rand.New(rand.NewPCG(21, 22))
		places, off := 0, 0
		for _, sz := range [][2]int{{32, 32}, {33, 40}, {200, 131}, {90, 300}, {513, 260}} {
			w, h := sz[0], sz[1]
			for _, par := range []Parallel{nil, goParallel} {
				y := make([]float64, w*h)
				for i := range y {
					// In single precision, as the search keeps a picture.
					y[i] = float64(float32(rng.NormFloat64()*3 + 4*math.Sin(float64(i%w)/5+float64(i/w)/9)))
				}
				d := &detector{w: w, h: h, par: par}
				mag, magMax, magBox := fullMaps(y, w, h)
				d.prepareOf(narrow(y), w)
				check := func(name string, got, want []float32) {
					for i, v := range want {
						g := halfAt(got, d.wp, d.hp, i/d.wp, i%d.wp)
						places++
						if g != v {
							off++
						}
						if math.Abs(float64(g-v)) > 1e-6*(1+math.Abs(float64(v))) {
							t.Fatalf("%dx%d %s at %d, %d: %g, want %g", w, h, name, i/d.wp, i%d.wp, g, v)
						}
					}
				}
				check("mag", d.mag, mag)
				check("magMax", d.magMax, magMax)
				d.searched()
				check("magBox", d.magBox, magBox)
			}
		}
		t.Logf("%d of %d places differ in the last bits", off, places)
	})
}

// boxWrap is the mean of v (rows of w) over the (2r+1)^2 window around
// each place, wrapping round (sums in double precision).
func boxWrap(v []float32, w, h, r int) []float32 {
	return boxWrapInto(make([]float32, len(v)), make([]float32, len(v)), v, w, h, r)
}

// boxWrapInto is boxWrap written to out, by way of tmp (both as long as v
// and apart from it and from each other).
func boxWrapInto(out, tmp, v []float32, w, h, r int) []float32 {
	out, tmp = out[:len(v)], tmp[:len(v)]
	n := float64(2*r + 1)
	for y := range h {
		row := v[y*w : y*w+w]
		var s float64
		for i := -r; i <= r; i++ {
			s += float64(row[mod(i, w)])
		}
		for x := range w {
			tmp[y*w+x] = float32(s / n)
			s += float64(row[mod(x+r+1, w)]) - float64(row[mod(x-r, w)])
		}
	}
	for x := range w {
		var s float64
		for i := -r; i <= r; i++ {
			s += float64(tmp[mod(i, h)*w+x])
		}
		for y := range h {
			out[y*w+x] = float32(s / n)
			s += float64(tmp[mod(y+r+1, h)*w+x]) - float64(tmp[mod(y-r, h)*w+x])
		}
	}
	return out
}

func boxWrap3(v []float32, w, h int) []float32 { return boxWrap(v, w, h, 1) }

// maxWrap3 is the largest of v over the 3 x 3 window around each place,
// wrapping round.
func maxWrap3(v []float32, w, h int) []float32 {
	return maxWrap3Into(make([]float32, len(v)), make([]float32, len(v)), v, w, h)
}

// maxWrap3Into is maxWrap3 written to out, by way of tmp (both as long as
// v and apart from it and from each other).
func maxWrap3Into(out, tmp, v []float32, w, h int) []float32 {
	out, tmp = out[:len(v)], tmp[:len(v)]
	for y := range h {
		for x := range w {
			tmp[y*w+x] = max(v[y*w+mod(x-1, w)], v[y*w+x], v[y*w+mod(x+1, w)])
		}
	}
	for y := range h {
		for x := range w {
			out[y*w+x] = max(tmp[mod(y-1, h)*w+x], tmp[y*w+x], tmp[mod(y+1, h)*w+x])
		}
	}
	return out
}
