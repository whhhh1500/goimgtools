package ops

import (
	"errors"
	"image"
	"image/color"
	"math"
	"math/big"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// Affine is sharp's affine (libvips 8.17's affine with its bilinear
// interpolator), worked out here from what libvips does, to the byte:
//
//   - The output is the box around the corners of the source moved by the
//     matrix (each side rounded half away from zero), without the offsets.
//   - Output pixel (x, y) takes the source at the inverse matrix times
//     (x + left - odx, y + top - ody), less (idx, idy): the corners of
//     pixels, not their centres. libvips works out that point afresh at
//     the start of each tile of 128 columns (each whole row when the matrix
//     only scales) and adds the inverse matrix's first column for each
//     column after, so the same is done here, in the same order.
//   - The source has a border of the background, a pixel above and to the
//     left and two below and to the right; a point whose floor is outside
//     0..width, 0..height is the background.
//   - With bicubic interpolation (Catmull-Rom, a window of 4 pixels, one
//     before the point) the border is two pixels above and to the left and
//     three below and to the right, the point is a pixel further in, and
//     the window's place is rounded to 1/64 of a pixel: the weights are
//     libvips' table of 65, times 4096 and dropped to whole numbers without
//     transparency (each row's sum plus 2048 shifted right by 12, then the
//     same down the rows, kept within 0 to 255); with it in double
//     precision, each row's sum and the result kept in single precision.
//     Nearest takes the pixel the point is in (a border of one pixel).
//   - Without transparency the four pixels about the point are weighted in
//     12-bit fixed point: X and Y the fractions times 4096, dropped to
//     whole numbers, c4 = Y·X>>12, c2 = (4096-Y)·X>>12, c3 = Y-c4,
//     c1 = 4096-Y-c2, and the sum plus 2048 shifted right by 12.
//   - With transparency (or a background that is not opaque, which sharp
//     gives an image an alpha channel for) the source is premultiplied in
//     single precision, the four pixels weighted in double precision, the
//     sum kept in single precision (the background put in as it is, not
//     premultiplied), divided again in single precision (0 where alpha is
//     below 0.01) and dropped to whole numbers.

// affineTile is the width of the tiles libvips works out a transform in.
const affineTile = 128

// Interpolations of Affine.
const (
	AffineBilinear = iota
	AffineNearest
	AffineBicubic
)

type affineMap struct {
	interp             int
	ia, ib, ic, id     float64 // the inverse matrix
	idx, idy, odx, ody float64
	left, top          int  // the output box's corner
	scaleOnly          bool // libvips works out whole rows
	float              bool // the single-precision path
	bg                 [4]uint8
}

// Affine moves src by the matrix (a, b; c, d) and the offsets, as sharp's
// affine (see affineMap), interpolating as interp says; the corners left
// are bg. The result is RGBA without transparency, NRGBA with.
func Affine(src pipeline.Source, a, b, c, d, idx, idy, odx, ody float64, bg color.Color, interp int) (pipeline.Source, error) {
	if interp < AffineBilinear || interp > AffineBicubic {
		return nil, errors.New("goimgtools: unknown Affine interpolation")
	}
	for _, v := range []float64{a, b, c, d, idx, idy, odx, ody} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errors.New("goimgtools: Affine takes finite numbers")
		}
	}
	det := float64(a*d) - float64(b*c)
	if math.Abs(det) < 0x1p-1021 { // twice the smallest normal number, as libvips
		return nil, errors.New("goimgtools: Affine matrix is singular")
	}
	tmp := 1 / det
	m := &affineMap{interp: interp, ia: tmp * d, ib: -tmp * b, ic: -tmp * c, id: tmp * a, idx: idx - 1, idy: idy - 1, odx: odx, ody: ody,
		scaleOnly: b == 0 && c == 0}
	sb := src.Bounds()
	w, h := float64(sb.Dx()), float64(sb.Dy())
	xs := [4]float64{0, float64(b * h), float64(a * w), float64(a*w) + float64(b*h)}
	ys := [4]float64{0, float64(d * h), float64(c * w), float64(c*w) + float64(d*h)}
	l, r, t, bo := xs[0], xs[0], ys[0], ys[0]
	for i := 1; i < 4; i++ {
		l, r = min(l, xs[i]), max(r, xs[i])
		t, bo = min(t, ys[i]), max(bo, ys[i])
	}
	round := func(v float64) int {
		if v > 0 {
			return int(v + 0.5)
		}
		return int(v - 0.5)
	}
	m.left, m.top = round(l), round(t)
	ow, oh := round(r-l), round(bo-t)
	if ow < 1 || oh < 1 || ow > 1<<24 || oh > 1<<24 {
		return nil, errors.New("goimgtools: Affine would make an image of no pixels, or too large")
	}
	n := color.NRGBAModel.Convert(bg).(color.NRGBA)
	m.bg = [4]uint8{n.R, n.G, n.B, n.A}
	opaque := pipeline.IsOpaque(src)
	m.float = !opaque || n.A != 255
	env := pipeline.EnvOf(src)
	return &rotated{
		src: pipeline.Map(src, func(*image.NRGBA) error { return nil }), env: env,
		rect:     image.Rect(0, 0, ow, oh),
		bgOpaque: n.A == 255,
		band:     rgbaBand{env: env},
		aff:      m,
		span:     math.Abs(m.ia) + math.Abs(m.ic),
		lean:     lean(m.ia, m.ic),
	}, nil
}

// renderAffine works out columns x0 to x1 of the rows of out through
// cache c (see affineMap).
func (t *rotated) renderAffine(out *image.RGBA, x0, x1 int, c *tileCache) error {
	m := t.aff
	tile := affineTile
	if m.scaleOnly {
		tile = t.rect.Dx()
	}
	// Bicubic's window starts a pixel further from the point (wo).
	wo := 0
	fill := [4]uint8{m.bg[0], m.bg[1], m.bg[2], 255}
	var s *sampler
	switch {
	case m.interp == AffineBicubic && m.float:
		wo, s = 1, &sampleBicubicF
	case m.interp == AffineBicubic:
		wo, s = 1, &sampleBicubic12
	case m.float:
		s = &sampleBilinearF
	default:
		s = &sampleBilinear12
	}
	if m.float {
		unpremultiply(fill[:], [4]float32{float32(m.bg[0]), float32(m.bg[1]), float32(m.bg[2]), float32(m.bg[3])})
	}
	// The whole parts of a point, less wo, from 0 to the source's size.
	in := &within{float64(wo), float64(t.sw + wo + 1), float64(t.sh + wo + 1)}
	xs, ys := c.xs[:], c.ys[:]
	for oy := out.Rect.Min.Y; oy < out.Rect.Max.Y; oy++ {
		dst := out.Pix[(oy-out.Rect.Min.Y)*out.Stride:]
		oyc := float64(oy+m.top) - m.ody
		for le := x0 / tile * tile; le < x1; le += tile {
			oxc := float64(le+m.left) - m.odx
			ix := float64(m.ia*oxc) + float64(m.ib*oyc) - m.idx + float64(wo)
			iy := float64(m.ic*oxc) + float64(m.id*oyc) - m.idy + float64(wo)
			ox := le
			for ; ox < x0; ox++ {
				ix, iy = ix+m.ia, iy+m.ic
			}
			for end := min(le+tile, x1); ox < end; {
				n := min(end-ox, len(xs))
				for i := range n {
					xs[i], ys[i] = ix, iy
					ix, iy = ix+m.ia, iy+m.ic
				}
				d := dst[4*ox : 4*(ox+n)]
				ox += n
				if m.interp != AffineNearest {
					if err := t.sample(d, xs[:n], ys[:n], s, c, in, fill, &m.bg); err != nil {
						return err
					}
					continue
				}
				for i := range n {
					q := d[4*i : 4*i+4 : 4*i+4]
					if !in.has(xs[i], ys[i]) {
						copy(q, fill[:])
						continue
					}
					p, err := t.pixel(c, int(xs[i])-1, int(ys[i])-1)
					if err != nil {
						return err
					}
					if p == nil {
						p = m.bg[:]
					}
					if !m.float {
						q[0], q[1], q[2], q[3] = p[0], p[1], p[2], 255
						continue
					}
					v := premulF(p)
					unpremultiply(q, [4]float32{float32(v[0]), float32(v[1]), float32(v[2]), float32(v[3])})
				}
			}
		}
	}
	return nil
}

// unpremultiply puts the single-precision premultiplied v into d as libvips
// gives it back: divided by alpha (nothing below 0.01) and dropped to whole
// numbers.
func unpremultiply(d []uint8, v [4]float32) {
	a := float64(v[3])
	var f float32
	if math.Abs(a) >= 0.01 {
		f = float32(255 / a)
	}
	for ch := 0; ch < 3; ch++ {
		d[ch] = castLevel(float64(f * v[ch]))
	}
	d[3] = castLevel(max(0, min(a, 255)))
}

// castLevel is libvips' cast of a float to 8 bits: kept within 0 to 255,
// the fraction dropped.
func castLevel(v float64) uint8 {
	return uint8(max(0, min(v, 255)))
}

// SinCosDegrees is the sine and cosine libvips works out for a turn by
// degrees (sharp's rotate): of ((degrees / 360) · 2) · π in double
// precision, each rounded to the nearest double, as a correctly rounded C
// library gives them. (math.Sincos can be a unit in the last place off,
// which at angles such as 30 degrees moves the box around the turned image
// by a pixel.) Angles beyond ±1e7 degrees, which libvips refuses, are
// taken modulo 360 first.
func SinCosDegrees(degrees float64) (sin, cos float64) {
	if math.Abs(degrees) > 1e7 {
		degrees = math.Mod(degrees, 360)
	}
	rad := float64(float64(degrees/360)*2) * math.Pi
	const prec = 320
	newF := func() *big.Float { return new(big.Float).SetPrec(prec) }
	x := newF().SetFloat64(rad)
	half := newF().Quo(bigPi, big.NewFloat(2))
	q, _ := newF().Quo(x, half).Float64()
	k := math.Round(q)
	r := newF().Sub(x, newF().Mul(half, newF().SetFloat64(k)))
	// The Taylor series of the sine and cosine at r, |r| about π/4 at most.
	r2 := newF().Mul(r, r)
	s, c := newF().Set(r), newF().SetInt64(1)
	ts, tc := newF().Set(r), newF().SetInt64(1)
	for n := int64(1); n < 400; n++ {
		ts.Neg(ts.Quo(ts.Mul(ts, r2), newF().SetInt64(2*n*(2*n+1))))
		tc.Neg(tc.Quo(tc.Mul(tc, r2), newF().SetInt64((2*n-1)*(2*n))))
		s.Add(s, ts)
		c.Add(c, tc)
		if tc.Sign() == 0 || tc.MantExp(nil) < -prec {
			break
		}
	}
	// Back to the quadrant of x.
	switch int64(math.Mod(k, 4)+4) % 4 {
	case 1:
		s, c = c, s.Neg(s)
	case 2:
		s, c = s.Neg(s), c.Neg(c)
	case 3:
		s, c = c.Neg(c), s
	}
	sin, _ = s.Float64()
	cos, _ = c.Float64()
	return sin, cos
}

// bigPi is π to 330 bits.
var bigPi, _, _ = big.ParseFloat("3.14159265358979323846264338327950288419716939937510582097494459230781640628620899862803482534211706798214808651", 10, 330, big.ToNearestEven)
