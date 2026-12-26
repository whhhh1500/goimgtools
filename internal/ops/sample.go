package ops

import (
	"encoding/binary"
	"math"

	"github.com/whhhh1500/goimgtools/internal/resize"
)

// Sampling the tiles of a rotated (see rotateany.go) at a run of points:
// the pixels around each point are read from the tile they are in, or put
// together where some are beyond the source, and weighted by one of the
// samplers below.

// window is where a sampler finds the pixels around points: the square of
// pixels from the one before places left of and above a point's whole part
// on, in px, whose rows are those of a tile.
type window struct {
	px []uint8
	// org is the whole part of the point whose pixels start at px[0], most
	// how much further right and down their start may be.
	org, most [2]int32
	half      float64 // taken from each point first
}

// place is where in px the pixels around (x, y) start, and the fractions
// of the point; ok is false when they are not all in the window.
func (w *window) place(x, y float64) (o int, fx, fy float64, ok bool) {
	x, y = x-w.half, y-w.half
	ix, iy := math.Floor(x), math.Floor(y)
	// Compared as they are: what NaN and the infinities are as integers
	// depends on the processor.
	lx, ly := ix-float64(w.org[0]), iy-float64(w.org[1])
	if !(lx >= 0 && lx <= float64(w.most[0]) && ly >= 0 && ly <= float64(w.most[1])) {
		return 0, 0, 0, false
	}
	return int(ly)*4*tileSide + 4*int(lx), x - ix, y - iy, true
}

// A sampler makes a pixel of dst for each of the points (xs[i], ys[i]) as
// long as their pixels are in w, and tells how many it made.
type sampler struct {
	side, before int
	half         float64
	do           func(dst []uint8, xs, ys []float64, w *window) int
	simd         func(dst *uint8, xs, ys *float64, n int, w *window) int
}

var (
	// libvips' interpolators as sharp's affine uses them (see affineMap):
	// in fixed point, or premultiplied in single precision.
	sampleBilinear12 = sampler{side: 2, before: 1, do: bilinear12, simd: bilinear12SIMD}
	sampleBicubic12  = sampler{side: 4, before: 3, do: bicubic12, simd: bicubic12SIMD}
	sampleBilinearF  = sampler{side: 2, before: 1, do: bilinearF, simd: bilinearFSIMD}
	sampleBicubicF   = sampler{side: 4, before: 3, do: bicubicF, simd: bicubicFSIMD}
	// Pillow's, in double precision.
	sampleBilinear = sampler{side: 2, half: 0.5, do: bilinear64, simd: bilinear64SIMD}
	sampleBicubic  = sampler{side: 4, before: 1, half: 0.5, do: bicubic64, simd: bicubic64SIMD}
)

// within is where points are in the image: from lo on, up to hiX and hiY.
type within struct{ lo, hiX, hiY float64 }

func (r *within) has(x, y float64) bool { // NaN is not
	return x >= r.lo && x < r.hiX && y >= r.lo && y < r.hiY
}

// sample makes a pixel of dst for each of the points (xs[i], ys[i]) with s,
// through cache c; those not within the image become fill. Pixels beyond
// the source's edges are border, or without one those at the edges.
func (t *rotated) sample(dst []uint8, xs, ys []float64, s *sampler, c *tileCache, in *within, fill [4]uint8, border *[4]uint8) error {
	n, w, bg := s.side, &c.w, binary.LittleEndian.Uint32(fill[:])
	w.half = s.half
	dst, ys = dst[:4*len(xs)], ys[:len(xs)]
	for i := 0; i < len(xs); {
		x, y := xs[i], ys[i]
		if !in.has(x, y) {
			binary.LittleEndian.PutUint32(dst[4*i:], bg)
			i++
			continue
		}
		ix, iy := int(math.Floor(x-s.half)), int(math.Floor(y-s.half))
		sx, sy := ix-s.before, iy-s.before
		run := 1 // points: the next one may be outside
		if sx >= 0 && sy >= 0 && sx+n <= t.sw && sy+n <= t.sh {
			tx, ty := int(uint32(sx)/uint32(t.step)), int(uint32(sy)/uint32(t.step))
			tl, err := c.tile(t.sc, ty*t.tilesX+tx)
			if err != nil {
				return err
			}
			run = len(xs) - i // those in the window are within the image
			x0, y0 := tx*t.step, ty*t.step
			w.px = tl
			w.org = [2]int32{int32(x0 + s.before), int32(y0 + s.before)}
			w.most = [2]int32{int32(min(tileSide, t.sw-x0) - n), int32(min(tileSide, t.sh-y0) - n)}
		} else {
			if err := t.gather(sx, sy, n, c, border); err != nil {
				return err
			}
			w.px, w.org, w.most = c.patch[:], [2]int32{int32(ix), int32(iy)}, [2]int32{}
		}
		if useWindowSIMD {
			i += s.simd(&dst[4*i], &xs[i], &ys[i], run, w)
		} else {
			i += s.do(dst[4*i:], xs[i:i+run], ys[i:i+run], w)
		}
	}
	return nil
}

// gather puts the n x n pixels from (sx, sy) on, some of which are beyond
// the source's edges, into c.patch, laid out as in a tile.
func (t *rotated) gather(sx, sy, n int, c *tileCache, border *[4]uint8) error {
	for j := range n {
		for i := range n {
			x, y := sx+i, sy+j
			d := c.patch[4*(tileSide*j+i):][:4]
			if border != nil && (x < 0 || y < 0 || x >= t.sw || y >= t.sh) {
				copy(d, border[:])
				continue
			}
			p, err := t.pixel(c, max(0, min(x, t.sw-1)), max(0, min(y, t.sh-1)))
			if err != nil {
				return err
			}
			copy(d, p)
		}
	}
	return nil
}

// samplerSide is how many pixels across are weighted for a point.
func samplerSide(interp, bilinear, bicubic int) int {
	switch interp {
	case bilinear:
		return 2
	case bicubic:
		return 4
	}
	return 1
}

// ---- libvips ----

func bilinear12(dst []uint8, xs, ys []float64, w *window) int {
	for i := range xs {
		o, fx, fy, ok := w.place(xs[i], ys[i])
		if !ok {
			return i
		}
		X, Y := uint32(float64(fx*4096)), uint32(float64(fy*4096))
		Yd := 4096 - Y
		c4, c2 := Y*X>>12, Yd*X>>12
		c3, c1 := Y-c4, Yd-c2
		p, q := w.px[o:o+8:o+8], w.px[o+4*tileSide:o+4*tileSide+8:o+4*tileSide+8]
		d := dst[4*i : 4*i+4 : 4*i+4]
		d[0] = uint8((c1*uint32(p[0]) + c2*uint32(p[4]) + c3*uint32(q[0]) + c4*uint32(q[4]) + 2048) >> 12)
		d[1] = uint8((c1*uint32(p[1]) + c2*uint32(p[5]) + c3*uint32(q[1]) + c4*uint32(q[5]) + 2048) >> 12)
		d[2] = uint8((c1*uint32(p[2]) + c2*uint32(p[6]) + c3*uint32(q[2]) + c4*uint32(q[6]) + 2048) >> 12)
		d[3] = 255
	}
	return len(xs)
}

// catmull16 and catmullF are resize.Catmull; alphas are the levels over
// 255.
var (
	catmull16 = func() (t [65][4]int16) {
		for i, k := range resize.Catmull.I {
			for j, v := range k {
				t[i][j] = int16(v)
			}
		}
		return t
	}()
	catmullF = resize.Catmull.F
	alphas   = func() (t [256]float32) {
		for a := range t {
			t[a] = float32(float64(a) / 255)
		}
		return t
	}()
)

// place64 is the fraction f of a point, in 1/64 as libvips rounds it.
func place64(f float64) int { return (int(float64(f*128)) + 1) >> 1 }

func bicubic12(dst []uint8, xs, ys []float64, w *window) int {
	for i := range xs {
		o, fx, fy, ok := w.place(xs[i], ys[i])
		if !ok {
			return i
		}
		cx, cy := &catmull16[place64(fx)], &catmull16[place64(fy)]
		x0, x1, x2, x3 := int32(cx[0]), int32(cx[1]), int32(cx[2]), int32(cx[3])
		d := dst[4*i : 4*i+4 : 4*i+4]
		for ch := range 3 {
			v := int32(2048)
			for j, c := range cy {
				q := w.px[o+4*tileSide*j+ch:][:13]
				v += int32(c) * ((x0*int32(q[0]) + x1*int32(q[4]) + x2*int32(q[8]) + x3*int32(q[12]) + 2048) >> 12)
			}
			d[ch] = uint8(max(0, min(v>>12, 255)))
		}
		d[3] = 255
	}
	return len(xs)
}

// premulF is a pixel premultiplied in single precision.
func premulF(p []uint8) [4]float64 {
	p = p[:4]
	a := alphas[p[3]]
	return [4]float64{float64(float32(p[0]) * a), float64(float32(p[1]) * a), float64(float32(p[2]) * a), float64(p[3])}
}

func bilinearF(dst []uint8, xs, ys []float64, w *window) int {
	for i := range xs {
		o, X, Y, ok := w.place(xs[i], ys[i])
		if !ok {
			return i
		}
		Xd, Yd := 1-X, 1-Y
		k := [4]float64{Xd * Yd, X * Yd, Xd * Y, X * Y}
		p, q := premulF(w.px[o:]), premulF(w.px[o+4:])
		r, s := premulF(w.px[o+4*tileSide:]), premulF(w.px[o+4*tileSide+4:])
		var v [4]float32
		for ch := range v {
			v[ch] = float32(float64(k[0]*p[ch]) + float64(k[1]*q[ch]) + float64(k[2]*r[ch]) + float64(k[3]*s[ch]))
		}
		unpremultiply(dst[4*i:4*i+4:4*i+4], v)
	}
	return len(xs)
}

func bicubicF(dst []uint8, xs, ys []float64, w *window) int {
	for i := range xs {
		o, fx, fy, ok := w.place(xs[i], ys[i])
		if !ok {
			return i
		}
		cx, cy := &catmullF[place64(fx)], &catmullF[place64(fy)]
		var r [4][4]float64
		for j := range r {
			q := w.px[o+4*tileSide*j:][:16]
			p0, p1, p2, p3 := premulF(q), premulF(q[4:]), premulF(q[8:]), premulF(q[12:])
			for ch := range r[j] {
				r[j][ch] = float64(float32(float64(cx[0]*p0[ch]) + float64(cx[1]*p1[ch]) + float64(cx[2]*p2[ch]) + float64(cx[3]*p3[ch])))
			}
		}
		var v [4]float32
		for ch := range v {
			v[ch] = float32(float64(cy[0]*r[0][ch]) + float64(cy[1]*r[1][ch]) + float64(cy[2]*r[2][ch]) + float64(cy[3]*r[3][ch]))
		}
		unpremultiply(dst[4*i:4*i+4:4*i+4], v)
	}
	return len(xs)
}

// ---- Pillow ----

// levels are the levels as float64: a load where a conversion takes
// longer.
var levels = func() (v [256]float64) {
	for i := range v {
		v[i] = float64(i)
	}
	return v
}()

func bilinear64(dst []uint8, xs, ys []float64, w *window) int {
	for i := range xs {
		o, dx, dy, ok := w.place(xs[i], ys[i])
		if !ok {
			return i
		}
		p, q := w.px[o:o+8:o+8], w.px[o+4*tileSide:o+4*tileSide+8:o+4*tileSide+8]
		d := dst[4*i : 4*i+4 : 4*i+4]
		for b := range d {
			a0, a1, b0, b1 := levels[p[b]], levels[p[b+4]], levels[q[b]], levels[q[b+4]]
			v1, v2 := a0+float64((a1-a0)*dx), b0+float64((b1-b0)*dx)
			d[b] = uint8(v1 + float64((v2-v1)*dy))
		}
	}
	return len(xs)
}

func bicubic64(dst []uint8, xs, ys []float64, w *window) int {
	for i := range xs {
		o, dx, dy, ok := w.place(xs[i], ys[i])
		if !ok {
			return i
		}
		d := dst[4*i : 4*i+4 : 4*i+4]
		for b := range d {
			var r [4]float64
			for j := range r {
				q := w.px[o+4*tileSide*j+b:][:13]
				v1, v2, v3, v4 := levels[q[0]], levels[q[4]], levels[q[8]], levels[q[12]]
				r[j] = v2 + float64(dx*((v3-v1)+float64(dx*(float64(2*(v1-v2))+v3-v4+float64(dx*(v2-v1-v3+v4))))))
			}
			v1, v2, v3, v4 := r[0], r[1], r[2], r[3]
			s := v2 + float64(dy*((v3-v1)+float64(dy*(float64(2*(v1-v2))+v3-v4+float64(dy*(v2-v1-v3+v4))))))
			d[b] = uint8(max(0, min(255, s)))
		}
	}
	return len(xs)
}
