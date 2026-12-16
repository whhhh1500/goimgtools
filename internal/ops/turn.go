// Copyright 2015 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the licenses/LICENSE-GO file.

package ops

import (
	"image"
	"io"
	"math"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// turner works out the turned overlay of RotateOverlay a run of rows at a
// time: draw.CatmullRom.Transform with draw.Src from an RGBA to an RGBA,
// ported from golang.org/x/image/draw (BSD, see licenses/LICENSE-GO) so
// that rows can be had apart and still come out as that function gives
// them for the whole picture. (Transform shifts its arithmetic by an
// offset taken from the part of the picture asked for, which changes the
// last bits of the weights.)
type turner struct {
	env      *pipeline.Env
	padded   *image.RGBA // the overlay, with a transparent pixel around it
	reserved int64
	w, h     int // the turned picture
	x0, y0   int // where its top-left corner goes
	// As Transform has them: dr the picture's pixels, adr those it fills
	// (relative to dr.Min), d2s from its pixels to padded's less bias.
	dr, adr        image.Rectangle
	d2s            f64.Aff3
	bias           image.Point
	xscale, yscale float64
	xw, yw         []float64
	// clear marks the blocks of 8×8 pixels of padded that are transparent
	// all over, bw blocks to a row: a pixel that reads only from those is
	// transparent itself, and left as it was cleared.
	clear []bool
	bw    int
}

// newTurner reads src (and closes it and closer) for a turn by deg degrees
// clockwise around its point (px, py) put at (cx, cy) of the image
// underneath, as RotateOverlay.
func newTurner(src pipeline.Source, closer io.Closer, deg, px, py, cx, cy float64) (*turner, error) {
	env := pipeline.EnvOf(src)
	defer func() {
		src.Close()
		if closer != nil {
			closer.Close()
		}
	}()
	tb := src.Bounds()
	w, h := float64(tb.Dx()), float64(tb.Dy())
	sin, cos := math.Sincos(deg * math.Pi / 180)
	at := func(u, v float64) (float64, float64) {
		u, v = u-px, v-py
		return cx + float64(u*cos) - float64(v*sin), cy + float64(u*sin) + float64(v*cos)
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, c := range [][2]float64{{-1, -1}, {w + 1, -1}, {-1, h + 1}, {w + 1, h + 1}} {
		x, y := at(c[0], c[1])
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	x0, y0 := int(math.Floor(minX)), int(math.Floor(minY))
	x1, y1 := int(math.Ceil(maxX)), int(math.Ceil(maxY))

	need := 4 * int64(tb.Dx()+2) * int64(tb.Dy()+2)
	if err := env.Budget.Reserve(need, "overlay image"); err != nil {
		return nil, err
	}
	t := &turner{env: env, reserved: need, w: x1 - x0, h: y1 - y0, x0: x0, y0: y0}
	t.padded = image.NewRGBA(image.Rect(0, 0, tb.Dx()+2, tb.Dy()+2))
	for next := tb.Min.Y; ; {
		s, err := nextStrip(src, tb, next)
		if err == io.EOF {
			if next != tb.Max.Y {
				err = io.ErrUnexpectedEOF
			} else {
				break
			}
		}
		if err != nil {
			t.release()
			return nil, err
		}
		r := s.Bounds()
		draw.Draw(t.padded, r.Sub(tb.Min).Add(image.Pt(1, 1)), s, r.Min, draw.Src)
		next = r.Max.Y
	}
	t.markClear()

	// A point (sx, sy) of padded is point (sx-1, sy-1) of the overlay.
	ox, oy := at(-1, -1)
	s2d := f64.Aff3{
		cos, -sin, ox - float64(x0),
		sin, cos, oy - float64(y0),
	}
	// What Kernel.Transform works out before its loop.
	sr := t.padded.Bounds()
	t.dr = transformRect(&s2d, &sr)
	adr := image.Rect(0, 0, t.w, t.h).Intersect(t.dr)
	if adr.Empty() || sr.Empty() {
		return t, nil // nothing to fill
	}
	d2s := invert(&s2d)
	bias := transformRect(&d2s, &adr).Min
	bias.X--
	bias.Y--
	d2s[2] -= float64(bias.X)
	d2s[5] -= float64(bias.Y)
	t.adr, t.d2s, t.bias = adr.Sub(t.dr.Min), d2s, bias
	t.xscale = abs(d2s[0])
	if s := abs(d2s[1]); t.xscale < s {
		t.xscale = s
	}
	t.yscale = abs(d2s[3])
	if s := abs(d2s[4]); t.yscale < s {
		t.yscale = s
	}
	return t, nil
}

func (t *turner) release() {
	t.env.Budget.Release(t.reserved)
	t.reserved, t.padded = 0, nil
}

// fill sets the pixels of dst, a run of whole rows of the turned picture
// (cleared beforehand), that the overlay reaches.
func (t *turner) fill(dst *image.RGBA) {
	if t.adr.Empty() {
		return
	}
	q, dr := draw.CatmullRom, t.dr
	// From here on as transform_RGBA_RGBA_Src, but for the rows of dst.
	xHalfWidth, xKernelArgScale := q.Support, 1.0
	if t.xscale > 1 {
		xHalfWidth *= t.xscale
		xKernelArgScale = 1 / t.xscale
	}
	yHalfWidth, yKernelArgScale := q.Support, 1.0
	if t.yscale > 1 {
		yHalfWidth *= t.yscale
		yKernelArgScale = 1 / t.yscale
	}
	nx, ny := 1+2*int(math.Ceil(xHalfWidth)), 1+2*int(math.Ceil(yHalfWidth))
	lo := max(t.adr.Min.Y, dst.Rect.Min.Y-dr.Min.Y)
	hi := min(t.adr.Max.Y, dst.Rect.Max.Y-dr.Min.Y)
	// The rows are shared out among the helpers: each pixel is worked out
	// on its own, so the result is the same however they are shared.
	parts := min(t.env.Helpers()+1, hi-lo)
	if parts <= 1 {
		if t.xw == nil {
			t.xw, t.yw = make([]float64, nx), make([]float64, ny)
		}
		t.rows(dst, lo, hi, xHalfWidth, xKernelArgScale, yHalfWidth, yKernelArgScale, t.xw, t.yw)
		return
	}
	t.env.Parallel(parts, func(p int) {
		a, z := lo+p*(hi-lo)/parts, lo+(p+1)*(hi-lo)/parts
		t.rows(dst, a, z, xHalfWidth, xKernelArgScale, yHalfWidth, yKernelArgScale, make([]float64, nx), make([]float64, ny))
	})
}

// rows is fill for the rows lo to hi of the picture (relative to dr), with
// weights of its own.
func (t *turner) rows(dst *image.RGBA, lo, hi int, xHalfWidth, xKernelArgScale, yHalfWidth, yKernelArgScale float64, xWeights, yWeights []float64) {
	q, src, sr := draw.CatmullRom, t.padded, t.padded.Rect
	dr, d2s, bias := t.dr, &t.d2s, t.bias
	for dy := int32(lo); dy < int32(hi); dy++ {
		dyf := float64(dr.Min.Y+int(dy)) + 0.5
		d := (dr.Min.Y+int(dy)-dst.Rect.Min.Y)*dst.Stride + (dr.Min.X+t.adr.Min.X-dst.Rect.Min.X)*4
		for dx := int32(t.adr.Min.X); dx < int32(t.adr.Max.X); dx, d = dx+1, d+4 {
			dxf := float64(dr.Min.X+int(dx)) + 0.5
			sx := float64(d2s[0]*dxf) + float64(d2s[1]*dyf) + d2s[2]
			sy := float64(d2s[3]*dxf) + float64(d2s[4]*dyf) + d2s[5]
			if !(image.Point{int(sx) + bias.X, int(sy) + bias.Y}).In(sr) {
				continue
			}

			sx += float64(bias.X)
			sx -= 0.5
			ix := int(math.Floor(sx - xHalfWidth))
			if ix < sr.Min.X {
				ix = sr.Min.X
			}
			jx := int(math.Ceil(sx + xHalfWidth))
			if jx > sr.Max.X {
				jx = sr.Max.X
			}
			sy += float64(bias.Y)
			sy -= 0.5
			iy := int(math.Floor(sy - yHalfWidth))
			if iy < sr.Min.Y {
				iy = sr.Min.Y
			}
			jy := int(math.Ceil(sy + yHalfWidth))
			if jy > sr.Max.Y {
				jy = sr.Max.Y
			}
			// Nothing but transparency under the kernel: the pixel is
			// transparent (as the sums would make it), and already so.
			if t.clearUnder(ix, jx, iy, jy) {
				continue
			}

			totalXWeight := 0.0
			for kx := ix; kx < jx; kx++ {
				xWeight := 0.0
				if t := abs((sx - float64(kx)) * xKernelArgScale); t < q.Support {
					xWeight = q.At(t)
				}
				xWeights[kx-ix] = xWeight
				totalXWeight += xWeight
			}
			for x := range xWeights[:jx-ix] {
				xWeights[x] /= totalXWeight
			}

			totalYWeight := 0.0
			for ky := iy; ky < jy; ky++ {
				yWeight := 0.0
				if t := abs((sy - float64(ky)) * yKernelArgScale); t < q.Support {
					yWeight = q.At(t)
				}
				yWeights[ky-iy] = yWeight
				totalYWeight += yWeight
			}
			for y := range yWeights[:jy-iy] {
				yWeights[y] /= totalYWeight
			}

			var pr, pg, pb, pa float64
			for ky := iy; ky < jy; ky++ {
				if yWeight := yWeights[ky-iy]; yWeight != 0 {
					for kx := ix; kx < jx; kx++ {
						if w := xWeights[kx-ix] * yWeight; w != 0 {
							pi := (ky-src.Rect.Min.Y)*src.Stride + (kx-src.Rect.Min.X)*4
							pru := uint32(src.Pix[pi+0]) * 0x101
							pgu := uint32(src.Pix[pi+1]) * 0x101
							pbu := uint32(src.Pix[pi+2]) * 0x101
							pau := uint32(src.Pix[pi+3]) * 0x101
							pr += float64(float64(pru) * w)
							pg += float64(float64(pgu) * w)
							pb += float64(float64(pbu) * w)
							pa += float64(float64(pau) * w)
						}
					}
				}
			}

			if pr > pa {
				pr = pa
			}
			if pg > pa {
				pg = pa
			}
			if pb > pa {
				pb = pa
			}

			dst.Pix[d+0] = uint8(fffftou(pr) >> 8)
			dst.Pix[d+1] = uint8(fffftou(pg) >> 8)
			dst.Pix[d+2] = uint8(fffftou(pb) >> 8)
			dst.Pix[d+3] = uint8(fffftou(pa) >> 8)
		}
	}
}

// The helpers of golang.org/x/image/draw that Transform uses.

func abs(f float64) float64 {
	if f < 0 {
		f = -f
	}
	return f
}

func fffftou(f float64) uint16 {
	i := int32(f + 0.5)
	if i > 0xffff {
		return 0xffff
	}
	if i > 0 {
		return uint16(i)
	}
	return 0
}

func invert(m *f64.Aff3) f64.Aff3 {
	m00 := +m[3*1+1]
	m01 := -m[3*0+1]
	m02 := +float64(m[3*1+2]*m[3*0+1]) - float64(m[3*1+1]*m[3*0+2])
	m10 := -m[3*1+0]
	m11 := +m[3*0+0]
	m12 := +float64(m[3*1+0]*m[3*0+2]) - float64(m[3*1+2]*m[3*0+0])

	det := float64(m00*m11) - float64(m10*m01)

	return f64.Aff3{
		m00 / det,
		m01 / det,
		m02 / det,
		m10 / det,
		m11 / det,
		m12 / det,
	}
}

func transformRect(s2d *f64.Aff3, sr *image.Rectangle) (dr image.Rectangle) {
	ps := [...]image.Point{
		{sr.Min.X, sr.Min.Y},
		{sr.Max.X, sr.Min.Y},
		{sr.Min.X, sr.Max.Y},
		{sr.Max.X, sr.Max.Y},
	}
	for i, p := range ps {
		sxf := float64(p.X)
		syf := float64(p.Y)
		dx := int(math.Floor(float64(s2d[0]*sxf) + float64(s2d[1]*syf) + s2d[2]))
		dy := int(math.Floor(float64(s2d[3]*sxf) + float64(s2d[4]*syf) + s2d[5]))
		if i == 0 {
			dr = image.Rectangle{
				Min: image.Point{dx + 0, dy + 0},
				Max: image.Point{dx + 1, dy + 1},
			}
			continue
		}
		if dr.Min.X > dx {
			dr.Min.X = dx
		}
		dx++
		if dr.Max.X < dx {
			dr.Max.X = dx
		}
		if dr.Min.Y > dy {
			dr.Min.Y = dy
		}
		dy++
		if dr.Max.Y < dy {
			dr.Max.Y = dy
		}
	}
	return dr
}

// markClear finds the blocks of padded that are transparent all over.
func (t *turner) markClear() {
	b := t.padded.Rect
	t.bw = (b.Dx() + 7) / 8
	bh := (b.Dy() + 7) / 8
	t.clear = make([]bool, t.bw*bh)
	for i := range t.clear {
		t.clear[i] = true
	}
	for y := 0; y < b.Dy(); y++ {
		row := t.padded.Pix[y*t.padded.Stride:][:4*b.Dx()]
		cb := t.clear[y/8*t.bw:][:t.bw]
		for x := 0; x < b.Dx(); x += 8 {
			for _, v := range row[4*x : 4*min(x+8, b.Dx())] {
				if v != 0 {
					cb[x/8] = false
					break
				}
			}
		}
	}
}

// clearUnder reports whether the pixels [ix, jx) × [iy, jy) of padded are
// all in blocks that are transparent all over.
func (t *turner) clearUnder(ix, jx, iy, jy int) bool {
	if ix >= jx || iy >= jy {
		return false // no pixel at all: the sums decide, as Transform's
	}
	for by := iy / 8; by <= (jy-1)/8; by++ {
		for bx := ix / 8; bx <= (jx-1)/8; bx++ {
			if !t.clear[by*t.bw+bx] {
				return false
			}
		}
	}
	return true
}
