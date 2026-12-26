package ops

import (
	"image"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/resize"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestSamplers: runs of points sampled from the tiles, with SIMD and
// without, give what the sums written out for each point give from the
// pixels read one by one, for images of sizes about those of the tiles and
// of the pixels around a point.
func TestSamplers(t *testing.T) {
	defer func(v bool) { useWindowSIMD = v }(useWindowSIMD)
	rng := rand.New(rand.NewPCG(105, 106))
	testSamplers(t, rng, 3*tileSide-5, 2*tileSide+7, 1500)
	sizes := []int{1, 2, 3, 4, 5, 28, 29, 30, 31, 32, 33, 34, 58, 60, 61, 62, 63, 64, 65}
	for i, w := range sizes {
		testSamplers(t, rng, w, sizes[rng.IntN(len(sizes))], 60)
		testSamplers(t, rng, sizes[rng.IntN(len(sizes))], sizes[len(sizes)-1-i], 60)
	}
}

func testSamplers(t *testing.T, rng *rand.Rand, sw, sh, rounds int) {
	b := make([]uint8, 4*sw*sh)
	for i := range b {
		b[i] = uint8(rng.Uint32())
		if i&3 == 3 && b[i] < 100 {
			b[i] = b[i] / 50 * 255 // often clear or opaque
		}
	}
	border := [4]uint8{250, 9, 130, 200}
	at := func(x, y int, edge bool) [4]uint8 {
		if !edge && (x < 0 || y < 0 || x >= sw || y >= sh) {
			return border
		}
		x, y = max(0, min(x, sw-1)), max(0, min(y, sh-1))
		return [4]uint8(b[4*(y*sw+x):])
	}
	level := func(v float64) uint8 { return uint8(max(0, min(255, v))) }
	cubic := func(v1, v2, v3, v4, d float64) float64 {
		p2 := -v1 + v3
		p3 := float64(2*(v1-v2)) + v3 - v4
		p4 := -v1 + v2 - v3 + v4
		return v2 + float64(d*(p2+float64(d*(p3+float64(d*p4)))))
	}
	pre := func(q [4]uint8, ch int) float64 {
		if ch == 3 {
			return float64(q[3])
		}
		return float64(float32(q[ch]) * float32(float64(q[3])/255))
	}
	single := func(v [4]float32) (d [4]uint8) {
		var f float32
		if a := float64(v[3]); math.Abs(a) >= 0.01 {
			f = float32(255 / a)
		}
		for ch := range 3 {
			d[ch] = level(float64(f * v[ch]))
		}
		d[3] = level(float64(v[3]))
		return d
	}
	for _, k := range []struct {
		name string
		s    *sampler
		want func(x, y float64) [4]uint8
	}{
		{"bilinear, fixed point", &sampleBilinear12, func(x, y float64) (d [4]uint8) {
			xi, yi := int(x), int(y)
			X, Y := int(float64(x-float64(xi))*4096), int(float64(y-float64(yi))*4096)
			c4, c2 := Y*X>>12, (4096-Y)*X>>12
			for ch := range 3 {
				d[ch] = uint8(((4096-Y-c2)*int(at(xi-1, yi-1, false)[ch]) + c2*int(at(xi, yi-1, false)[ch]) +
					(Y-c4)*int(at(xi-1, yi, false)[ch]) + c4*int(at(xi, yi, false)[ch]) + 2048) >> 12)
			}
			d[3] = 255
			return d
		}},
		{"bicubic, fixed point", &sampleBicubic12, func(x, y float64) (d [4]uint8) {
			cx := resize.Catmull.I[(int(float64(x*64)*2)&127+1)>>1]
			cy := resize.Catmull.I[(int(float64(y*64)*2)&127+1)>>1]
			for ch := range 3 {
				v := 2048
				for j := range 4 {
					s := 2048
					for i := range 4 {
						s += cx[i] * int(at(int(x)-3+i, int(y)-3+j, false)[ch])
					}
					v += cy[j] * (s >> 12)
				}
				d[ch] = uint8(max(0, min(v>>12, 255)))
			}
			d[3] = 255
			return d
		}},
		{"bilinear, premultiplied", &sampleBilinearF, func(x, y float64) [4]uint8 {
			xi, yi := int(x), int(y)
			X, Y := x-float64(xi), y-float64(yi)
			w := [4]float64{float64((1 - X) * (1 - Y)), float64(X * (1 - Y)), float64((1 - X) * Y), float64(X * Y)}
			var v [4]float32
			for ch := range v {
				var s float64
				for k := range w {
					s += float64(w[k] * pre(at(xi-1+k%2, yi-1+k/2, false), ch))
				}
				v[ch] = float32(s)
			}
			return single(v)
		}},
		{"bicubic, premultiplied", &sampleBicubicF, func(x, y float64) [4]uint8 {
			cx := resize.Catmull.F[(int(float64(x*64)*2)&127+1)>>1]
			cy := resize.Catmull.F[(int(float64(y*64)*2)&127+1)>>1]
			var v [4]float32
			for ch := range v {
				var s float64
				for j := range 4 {
					var r float64
					for i := range 4 {
						r += float64(cx[i] * pre(at(int(x)-3+i, int(y)-3+j, false), ch))
					}
					s += float64(cy[j] * float64(float32(r)))
				}
				v[ch] = float32(s)
			}
			return single(v)
		}},
		{"Pillow's bilinear", &sampleBilinear, func(x, y float64) (d [4]uint8) {
			x, y = x-0.5, y-0.5
			fx, fy := math.Floor(x), math.Floor(y)
			lerp := func(a, b uint8, d float64) float64 { return float64(a) + float64((float64(b)-float64(a))*d) }
			for ch := range d {
				p := func(i, j int) uint8 { return at(int(fx)+i, int(fy)+j, true)[ch] }
				v1, v2 := lerp(p(0, 0), p(1, 0), x-fx), lerp(p(0, 1), p(1, 1), x-fx)
				d[ch] = uint8(v1 + float64((v2-v1)*(y-fy)))
			}
			return d
		}},
		{"Pillow's bicubic", &sampleBicubic, func(x, y float64) (d [4]uint8) {
			x, y = x-0.5, y-0.5
			fx, fy := math.Floor(x), math.Floor(y)
			for ch := range d {
				var r [4]float64
				for j := range r {
					p := func(i int) float64 { return float64(at(int(fx)-1+i, int(fy)-1+j, true)[ch]) }
					r[j] = cubic(p(0), p(1), p(2), p(3), x-fx)
				}
				d[ch] = level(cubic(r[0], r[1], r[2], r[3], y-fy))
			}
			return d
		}},
	} {
		// The points the callers give: up to a pixel past the image for
		// libvips' (whose points are a pixel, or two, further in).
		src := &image.NRGBA{Pix: b, Stride: 4 * sw, Rect: image.Rect(0, 0, sw, sh)}
		r := &rotated{env: pipeline.NewEnv(0, t.TempDir()), rect: image.Rect(0, 0, 1, 1), span: 1}
		r.src = pipeline.FromImage(src, r.env)
		switch interp := map[int]int{2: AffineBilinear, 4: AffineBicubic}[k.s.side]; {
		case k.s.half == 0:
			r.aff = &affineMap{interp: interp}
		case k.s.side == 2:
			r.pil = &pillowMap{filter: PillowBilinear}
		default:
			r.pil = &pillowMap{filter: PillowBicubic}
		}
		if err := r.load(); err != nil {
			t.Fatal(err)
		}
		// So few slots that the tiles displace one another.
		nTiles := r.tilesX * r.tilesY
		c := newTileCache(nTiles, min(2, nTiles), 1+rng.IntN(2))
		lo, hiX, hiY, b := 0.0, float64(sw), float64(sh), (*[4]uint8)(nil)
		if k.s.half == 0 {
			lo, b = float64(k.s.side/4), &border
			hiX, hiY = hiX+lo+1, hiY+lo+1
		}
		fill := [4]uint8{1, 2, 3, 4}
		in := &within{lo, hiX, hiY}
		for _, simd := range []bool{false, useWindowSIMD} {
			useWindowSIMD = simd
			for range rounds {
				// A line of points, or points anywhere.
				var xs, ys [40]float64
				x, y, a := rng.Float64()*hiX, rng.Float64()*hiY, rng.Float64()*7
				dx, dy := math.Cos(a)*rng.Float64()*2, math.Sin(a)
				for i := range xs {
					if xs[i], ys[i] = x+float64(float64(i)*dx), y+float64(float64(i)*dy); a > 6 {
						xs[i], ys[i] = rng.Float64()*hiX, rng.Float64()*hiY
					}
					if i%5 == 0 {
						xs[i], ys[i] = math.Floor(xs[i])+0.5, math.Floor(ys[i]*2)/2
					}
				}
				if a > 5.5 {
					xs[7], ys[9], xs[11], ys[13] = math.NaN(), math.Inf(1), -1e300, 1e10
				}
				got := make([]uint8, 4*len(xs))
				if err := r.sample(got, xs[:], ys[:], k.s, c, in, fill, b); err != nil {
					t.Fatal(err)
				}
				for i := range xs {
					want := fill
					if in.has(xs[i], ys[i]) {
						want = k.want(xs[i], ys[i])
					}
					if [4]uint8(got[4*i:]) != want {
						t.Fatalf("%d x %d, %s, SIMD %v, (%v, %v): %v, want %v", sw, sh, k.name, simd, xs[i], ys[i], got[4*i:4*i+4], want)
					}
				}
			}
		}
		// And the pixels one by one, as for the nearest.
		for range rounds {
			x, y := rng.IntN(sw), rng.IntN(sh)
			if p, err := r.pixel(c, x, y); err != nil || [4]uint8(p) != at(x, y, true) {
				t.Fatalf("%d x %d, %s: pixel (%d, %d) is %v, %v", sw, sh, k.name, x, y, p, err)
			}
		}
		if err := r.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
