// Copyright 2015 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the licenses/LICENSE-GO file.

// Package resize scales a pipeline.Source with a separable kernel, one source row
// at a time. The weights (newDistrib) and the per-pixel arithmetic are those
// of golang.org/x/image/draw (v0.47.0, scale.go / impl.go), so the output is
// byte-identical to
//
//	q.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
//
// with dst an *image.RGBA. x/image keeps a dstWidth × srcHeight buffer of
// float64 quadruples between its two passes; here each source row is scaled
// horizontally and added straight into the few destination rows it
// contributes to, in the same order x/image adds them, so memory is a handful
// of rows. When the image grows down, a source row reaches many destination
// rows; then the few source rows a destination row takes are kept instead,
// and it is summed from them, in the same order.
package resize

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math"

	"golang.org/x/image/draw"

	"github.com/whhhh1500/goimgtools/internal/pixels"
	"github.com/whhhh1500/goimgtools/pipeline"
)

type source struct {
	i, j               int32
	invTotalWeight     float64
	invTotalWeightFFFF float64
}

type contrib struct {
	coord  int32
	weight float64
}

type distrib struct {
	sources  []source
	contribs []contrib
}

// newDistrib is x/image/draw's newDistrib, statement for statement, except
// that the extent of the source the dw outputs span is given separately
// (ext). x/image always spans the whole source, ext == sw; Shrink leaves a
// last column or row that stands for only part of a cell, and then ext is a
// little less than sw.
func newDistrib(q *draw.Kernel, dw, sw int32, ext float64) distrib {
	scale := ext / float64(dw)
	halfWidth, kernelArgScale := q.Support, 1.0
	if scale > 1 {
		halfWidth *= scale
		kernelArgScale = 1 / scale
	}

	n, sources := int32(0), make([]source, dw)
	for x := range sources {
		center := float64((float64(x)+0.5)*scale) - 0.5
		i := int32(math.Floor(center - halfWidth))
		if i < 0 {
			i = 0
		}
		j := int32(math.Ceil(center + halfWidth))
		if j > sw {
			j = sw
			if j < i {
				j = i
			}
		}
		sources[x] = source{i: i, j: j, invTotalWeight: center}
		n += j - i
	}

	contribs := make([]contrib, 0, n)
	for k, b := range sources {
		totalWeight := 0.0
		l := int32(len(contribs))
		for coord := b.i; coord < b.j; coord++ {
			t := abs((b.invTotalWeight - float64(coord)) * kernelArgScale)
			if t >= q.Support {
				continue
			}
			weight := q.At(t)
			if weight == 0 {
				continue
			}
			totalWeight += weight
			contribs = append(contribs, contrib{coord, weight})
		}
		totalWeight = 1 / totalWeight
		sources[k] = source{
			i:                  l,
			j:                  int32(len(contribs)),
			invTotalWeight:     totalWeight,
			invTotalWeightFFFF: totalWeight / 0xffff,
		}
	}
	return distrib{sources, contribs}
}

func abs(f float64) float64 {
	if f < 0 {
		f = -f
	}
	return f
}

// ftou converts the range [0.0, 1.0] to [0, 0xffff], as x/image does.
func ftou(f float64) uint16 {
	i := int32(float64(0xffff*f) + 0.5)
	if i > 0xffff {
		return 0xffff
	}
	if i > 0 {
		return uint16(i)
	}
	return 0
}

func ycbcrToRGB16(yy, cb, cr uint8) (uint32, uint32, uint32) {
	pyy1 := int(yy) * 0x10101
	pcb1 := int(cb) - 128
	pcr1 := int(cr) - 128
	pru := (pyy1 + 91881*pcr1) >> 8
	pgu := (pyy1 - 22554*pcb1 - 46802*pcr1) >> 8
	pbu := (pyy1 + 116130*pcb1) >> 8
	if pru < 0 {
		pru = 0
	} else if pru > 0xffff {
		pru = 0xffff
	}
	if pgu < 0 {
		pgu = 0
	} else if pgu > 0xffff {
		pgu = 0xffff
	}
	if pbu < 0 {
		pbu = 0
	} else if pbu > 0xffff {
		pbu = 0xffff
	}
	return uint32(pru), uint32(pgu), uint32(pbu)
}

// clamp16 holds v to the range of 16 bits, as ycbcrToRGB16 does.
func clamp16(v int) int {
	if v < 0 {
		return 0
	}
	if v > 0xffff {
		return 0xffff
	}
	return v
}

// constAlpha reports whether x/image's fast path for this source type keeps
// the intermediate alpha fixed at 1 (Gray, and YCbCr 444/422/420/440).
func constAlpha(m image.Image) bool {
	switch s := m.(type) {
	case *image.Gray:
		return true
	case *image.YCbCr:
		switch s.SubsampleRatio {
		case image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422,
			image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440:
			return true
		}
	}
	return false
}

// readRow converts row y of strip m to the 16-bit premultiplied values
// (as float64, which is how the horizontal pass uses them) x/image's horizontal pass reads, following its type dispatch
// (Gray, NRGBA, RGBA, YCbCr, RGBA64Image, then At).
func readRow(m image.Image, y int, out [][4]float64) {
	b := m.Bounds()
	x0, sw := b.Min.X, len(out)
	switch s := m.(type) {
	case *image.Gray:
		base := (y-s.Rect.Min.Y)*s.Stride + x0 - s.Rect.Min.X
		for x, p := range s.Pix[base : base+sw] {
			v := float64(uint32(p) * 0x101)
			out[x] = [4]float64{v, v, v, 0}
		}
		return
	case *image.NRGBA:
		base := (y-s.Rect.Min.Y)*s.Stride + (x0-s.Rect.Min.X)*4
		pix := s.Pix[base : base+sw*4]
		if n := sw &^ 3; useRowSIMD && n > 0 {
			nrgbaRowSIMD(&out[0], &pix[0], n)
			out, pix = out[n:], pix[4*n:]
		}
		for x := range out {
			p := pix[x*4 : x*4+4 : x*4+4]
			pau := uint32(p[3]) * 0x101
			out[x] = [4]float64{
				float64(uint32(p[0]) * pau / 0xff),
				float64(uint32(p[1]) * pau / 0xff),
				float64(uint32(p[2]) * pau / 0xff),
				float64(pau),
			}
		}
		return
	case *image.RGBA:
		base := (y-s.Rect.Min.Y)*s.Stride + (x0-s.Rect.Min.X)*4
		pix := s.Pix[base : base+sw*4]
		if useSIMD && sw > 0 {
			rgbaRowSIMD(&out[0], &pix[0], sw)
			return
		}
		for x := range out {
			p := pix[x*4 : x*4+4 : x*4+4]
			out[x] = [4]float64{
				float64(uint32(p[0]) * 0x101),
				float64(uint32(p[1]) * 0x101),
				float64(uint32(p[2]) * 0x101),
				float64(uint32(p[3]) * 0x101),
			}
		}
		return
	case *image.YCbCr:
		if constAlpha(s) {
			// The offsets are YOffset / COffset with the row part hoisted.
			yrow := s.Y[s.YOffset(x0, y):]
			cb, cr := s.Cb[s.COffset(s.Rect.Min.X, y):], s.Cr[s.COffset(s.Rect.Min.X, y):]
			switch s.SubsampleRatio {
			case image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422:
				// Two pixels side by side share their chroma, and with it
				// most of the arithmetic of ycbcrToRGB16: the terms that
				// depend on the chroma are worked out once for the pair.
				c0 := s.Rect.Min.X / 2
				x := 0
				if x0&1 == 1 && sw > 0 { // the second pixel of a pair comes first
					pj := x0/2 - c0
					r, g, b := ycbcrToRGB16(yrow[0], cb[pj], cr[pj])
					out[0] = [4]float64{float64(r), float64(g), float64(b), 0}
					x = 1
				}
				for ; x+1 < sw; x += 2 {
					pj := (x0+x)/2 - c0
					pcb1, pcr1 := int(cb[pj])-128, int(cr[pj])-128
					ra, ga, ba := 91881*pcr1, -22554*pcb1-46802*pcr1, 116130*pcb1
					for k := x; k < x+2; k++ {
						pyy1 := int(yrow[k]) * 0x10101
						out[k] = [4]float64{float64(clamp16((pyy1 + ra) >> 8)), float64(clamp16((pyy1 + ga) >> 8)), float64(clamp16((pyy1 + ba) >> 8)), 0}
					}
				}
				if x < sw {
					pj := (x0+x)/2 - c0
					r, g, b := ycbcrToRGB16(yrow[x], cb[pj], cr[pj])
					out[x] = [4]float64{float64(r), float64(g), float64(b), 0}
				}
			default: // 444, 440
				c0 := x0 - s.Rect.Min.X
				for x := range out {
					r, g, b := ycbcrToRGB16(yrow[x], cb[c0+x], cr[c0+x])
					out[x] = [4]float64{float64(r), float64(g), float64(b), 0}
				}
			}
			return
		}
		// Other subsampling ratios take x/image's generic At path.
		for x := range out {
			r, g, b, a := m.At(x0+x, y).RGBA()
			out[x] = [4]float64{float64(r), float64(g), float64(b), float64(a)}
		}
		return
	case *image.Paletted:
		// Same values as the RGBA64Image case below, with each palette
		// entry converted once per row instead of once per pixel.
		var lut [256][4]float64
		n := min(len(s.Palette), 256)
		for i, c := range s.Palette[:n] {
			r, g, b, a := c.RGBA()
			lut[i] = [4]float64{float64(r & 0xffff), float64(g & 0xffff), float64(b & 0xffff), float64(a & 0xffff)}
		}
		base := (y-s.Rect.Min.Y)*s.Stride + x0 - s.Rect.Min.X
		for x, p := range s.Pix[base : base+sw] {
			if int(p) >= n { // let the standard path decide (it panics)
				pu := s.RGBA64At(x0+x, y)
				out[x] = [4]float64{float64(pu.R), float64(pu.G), float64(pu.B), float64(pu.A)}
				continue
			}
			out[x] = lut[p]
		}
		return
	case *image.RGBA64:
		pix := s.Pix[(y-s.Rect.Min.Y)*s.Stride+8*(x0-s.Rect.Min.X):][:8*sw]
		for x := range out {
			v := binary.BigEndian.Uint64(pix[8*x:])
			out[x] = [4]float64{float64(uint32(v >> 48)), float64(uint32(v >> 32 & 0xffff)), float64(uint32(v >> 16 & 0xffff)), float64(uint32(v & 0xffff))}
		}
		return
	case *image.NRGBA64:
		pix := s.Pix[(y-s.Rect.Min.Y)*s.Stride+8*(x0-s.Rect.Min.X):][:8*sw]
		for x := range out {
			v := binary.BigEndian.Uint64(pix[8*x:])
			a := uint32(v & 0xffff)
			r, g, b := uint32(v>>48), uint32(v>>32&0xffff), uint32(v>>16&0xffff)
			if a != 0xffff {
				r, g, b = r*a/0xffff, g*a/0xffff, b*a/0xffff
			}
			out[x] = [4]float64{float64(r), float64(g), float64(b), float64(a)}
		}
		return
	case image.RGBA64Image:
		for x := range out {
			pu := s.RGBA64At(x0+x, y)
			out[x] = [4]float64{float64(pu.R), float64(pu.G), float64(pu.B), float64(pu.A)}
		}
		return
	}
	for x := range out {
		r, g, b, a := m.At(x0+x, y).RGBA()
		out[x] = [4]float64{float64(r), float64(g), float64(b), float64(a)}
	}
}

// readRowGray is readRow for a greyscale source: the one value x/image
// reads into each of red, green and blue.
func readRowGray(m image.Image, y int, out []float64) {
	b := m.Bounds()
	x0, sw := b.Min.X, len(out)
	if s, ok := m.(*image.Gray); ok {
		base := (y-s.Rect.Min.Y)*s.Stride + x0 - s.Rect.Min.X
		for x, p := range s.Pix[base : base+sw] {
			out[x] = float64(uint32(p) * 0x101)
		}
		return
	}
	if s, ok := m.(*image.Gray16); ok {
		pix := s.Pix[(y-s.Rect.Min.Y)*s.Stride+2*(x0-s.Rect.Min.X):][:2*sw]
		for x := range out {
			out[x] = float64(binary.BigEndian.Uint16(pix[2*x:]))
		}
		return
	}
	for x := range out {
		r, _, _, _ := m.At(x0+x, y).RGBA()
		out[x] = float64(r)
	}
}

// open is a destination row still receiving source rows.
type open struct {
	acc []([4]float64)
	k   int32 // next contrib index
	// For a greyscale source: one value per pixel, and the alpha every
	// pixel of the row has in common.
	g  []float64
	pa float64
}

type scaler struct {
	src    pipeline.Source
	env    *pipeline.Env
	rows   *pipeline.RowReader
	sb     image.Rectangle
	dw, dh int
	hz, vt distrib
	first  []int32
	row    [][4]float64
	tmp    [][4]float64
	opens  []open // destination rows [dLo, dLo+len(opens))
	free   [][][4]float64
	dLo    int // next destination row to emit
	sy     int // next source row (relative to sb.Min.Y)
	band   *image.RGBA
	// A greyscale source is scaled as one channel and stays greyscale:
	// the values are the ones the red, green and blue of the four-channel
	// path would all get, at a quarter of the memory and the work.
	gray  bool
	grow  []float64
	gtmp  []float64
	gfree [][]float64
	gband *image.Gray
	// deep: a source of 16-bit samples gives 16-bit strips (RGBA64,
	// Gray16), the values x/image's Scale gives such a destination.
	deep     bool
	band64   *image.RGBA64
	gband16  *image.Gray16
	n        int
	reserved int64
	// gather: when the image grows down, the scaled source rows are kept
	// (ring, gring: source row y in slot y % len) and each destination row
	// is summed from them when its last one is in (into acc or gacc, which
	// have room for sumRun pixels for each part, at being the rows), with
	// the same terms in the same order: far fewer rows than the destination
	// rows open at once would be (a 16-pixel icon made 3000 high holds
	// 1500 of them). used tells the source rows any destination row takes.
	gather     bool
	ring       [][][4]float64
	gring      [][]float64
	acc        [][4]float64
	gacc       []float64
	at         []*[4]float64
	used       []bool
	constAlpha bool
	started    bool
	done       bool
	err        error
	// lin, in linear light (ScaleLinear), converts the levels.
	lin *linTable

	// With helpers, the destination columns are shared out in parts, each
	// reading the source columns it needs into a row of its own.
	parts  []part
	takers []taker
}

// sumRun is how many pixels gatherRow sums at a time.
const sumRun = 64

// part is a share of the destination columns, [x0, x1), which take the
// source columns [s0, s1).
type part struct {
	x0, x1, s0, s1 int
	row            [][4]float64
	grow           []float64
}

// taker is an open row that takes the current source row, with its weight.
type taker struct {
	o *open
	w float64
}

type subImager interface {
	SubImage(image.Rectangle) image.Image
}

// Scale returns a Source holding src scaled to dw × dh with kernel q (for
// example draw.CatmullRom): *image.Gray strips for a greyscale source,
// *image.RGBA strips for every other.
func Scale(src pipeline.Source, dw, dh int, q *draw.Kernel) (pipeline.Source, error) {
	b := src.Bounds()
	return ScaleExtent(src, dw, dh, q, float64(b.Dx()), float64(b.Dy()))
}

// ScaleExtent is Scale for a source whose last column and row may stand for
// less than a full pixel: the result spans ew × eh source pixels (at most
// the size of src) instead of all of them. It is used after Shrink, where
// ew × eh is the original size divided by the shrink factor.
func ScaleExtent(src pipeline.Source, dw, dh int, q *draw.Kernel, ew, eh float64) (pipeline.Source, error) {
	s, err := newScaler(src, dw, dh, q, ew, eh, false)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// newScaler is ScaleExtent; linear tells that ScaleLinear is to set lin.
func newScaler(src pipeline.Source, dw, dh int, q *draw.Kernel, ew, eh float64, linear bool) (*scaler, error) {
	sb := src.Bounds()
	if !(ew > 0 && ew <= float64(sb.Dx()) && eh > 0 && eh <= float64(sb.Dy())) {
		return nil, errors.New("goimgtools: resize extent outside the image")
	}
	if dw <= 0 || dh <= 0 || sb.Dx() <= 0 || sb.Dy() <= 0 {
		return nil, errors.New("goimgtools: resize with an empty size")
	}
	if dw > math.MaxInt32/8 || dh > math.MaxInt32/8 || sb.Dx() > math.MaxInt32/8 || sb.Dy() > math.MaxInt32/8 {
		return nil, errors.New("goimgtools: resize dimensions too large")
	}
	s := &scaler{src: src, env: pipeline.EnvOf(src), sb: sb, dw: dw, dh: dh}
	model := src.ColorModel()
	s.gray = model == color.GrayModel || model == color.Gray16Model
	s.deep = model == color.RGBA64Model || model == color.NRGBA64Model || model == color.Gray16Model
	// Bytes per pixel: of a strip, and of a row of sums.
	bpp, fpp := int64(4), int64(32)
	if s.gray {
		bpp, fpp = 1, 8
	}
	if s.deep {
		bpp *= 2
	}
	s.n = pipeline.StripRows(int64(dw)*bpp, dh)
	if s.env.Helpers() == 0 {
		s.n = pixels.FewRows(s.n, int64(dw)*bpp)
	}

	// Weight tables: 16 bytes per contribution, 32 per destination column/row.
	kw := func(d, sdim int) int64 {
		per := float64(2*q.Support*math.Max(1, float64(sdim)/float64(d))) + 2
		return int64(float64(d)*per)*16 + int64(d)*32
	}
	need := kw(dw, sb.Dx()) + kw(dh, sb.Dy()) +
		int64(sb.Dx())*fpp + int64(dw)*fpp + int64(dw)*bpp*int64(s.n) + int64(dh)*8
	if err := s.env.Budget.Reserve(need, "resize tables"); err != nil {
		return nil, err
	}
	s.reserved = need
	s.hz = newDistrib(q, int32(dw), int32(sb.Dx()), ew)
	s.vt = newDistrib(q, int32(dh), int32(sb.Dy()), eh)

	// first[d] is the source row at which destination row d must be open:
	// the earliest first contribution of d or any later row. (Zero weights
	// are dropped from the tables, so first contributions are not strictly
	// ordered by row.)
	s.first = make([]int32, dh)
	next := int32(math.MaxInt32)
	for d := dh - 1; d >= 0; d-- {
		if v := s.vt.sources[d]; v.i != v.j {
			next = min(next, s.vt.contribs[v.i].coord)
		}
		s.first[d] = next
	}
	// The most destination rows open at once decides the accumulator memory.
	// Rows are emitted in order, so a row stays open until every earlier row
	// has its last contribution.
	maxOpen, lo, lastMax := 1, 0, int32(-1)
	lasts := make([]int32, dh) // running max of last contributions
	for d := range lasts {
		if v := s.vt.sources[d]; v.i != v.j {
			lastMax = max(lastMax, s.vt.contribs[v.j-1].coord)
		}
		lasts[d] = lastMax
	}
	for d := 0; d < dh; d++ {
		for lo < d && lasts[lo] < s.first[d] {
			lo++
		}
		maxOpen = max(maxOpen, d-lo+1)
	}
	// Kept source rows: a destination row is summed once the source has
	// reached the last contribution of it and of every row before it, and
	// it needs its rows from its first contribution on.
	keep := 1
	for d, v := range s.vt.sources {
		if v.i != v.j {
			keep = max(keep, int(lasts[d]-s.vt.contribs[v.i].coord)+1)
		}
	}
	s.gather = keep < maxOpen
	accBytes := int64(maxOpen) * int64(dw) * fpp
	what := "resize accumulators"
	if s.gather {
		accBytes = (int64(keep)*int64(dw)+int64(s.env.Helpers()+1)*sumRun)*fpp + int64(sb.Dy())
		what = "resize source rows"
	}
	if err := s.env.Budget.Reserve(accBytes, what); err != nil {
		s.env.Budget.Release(s.reserved)
		return nil, err
	}
	s.reserved += accBytes
	if s.gather {
		s.used = make([]bool, sb.Dy())
		for _, c := range s.vt.contribs {
			s.used[c.coord] = true
		}
		if s.gray {
			s.gring, s.gacc = make([][]float64, keep), make([]float64, (s.env.Helpers()+1)*sumRun)
			for i := range s.gring {
				s.gring[i] = make([]float64, dw)
			}
		} else {
			s.ring, s.acc = make([][][4]float64, keep), make([][4]float64, (s.env.Helpers()+1)*sumRun)
			for i := range s.ring {
				s.ring[i] = make([][4]float64, dw)
			}
		}
	}

	if s.gray {
		s.grow = make([]float64, sb.Dx())
		s.gtmp = make([]float64, dw)
		if s.deep {
			s.gband16 = image.NewGray16(image.Rect(0, 0, dw, s.n))
		} else {
			s.gband = image.NewGray(image.Rect(0, 0, dw, s.n))
		}
	} else {
		s.row = make([][4]float64, sb.Dx())
		s.tmp = make([][4]float64, dw)
		if s.deep {
			s.band64 = image.NewRGBA64(image.Rect(0, 0, dw, s.n))
		} else {
			s.band = image.NewRGBA(image.Rect(0, 0, dw, s.n))
		}
	}
	if err := s.share(fpp, linear); err != nil {
		s.env.Budget.Release(s.reserved)
		return nil, err
	}
	s.rows = pipeline.NewRowReader(src)
	return s, nil
}

// shareAll shares the rows however little work there is, for tests.
var shareAll bool

// worthSharing reports whether there is enough work in a source row to
// share it out. Every row is handed to the helpers anew, which takes some
// microseconds, so sharing rows of little work takes longer than not (at
// 2400 to 1200 columns a quarter longer for colour with transparency, two
// thirds for grey). Work is counted in the levels read and the products of
// the two passes, and took 0.6ns each for opaque colour of 8 bits with
// SIMD, 0.4ns for grey of 8 bits and 0.9 to 1.9ns for the others; about
// 28 microseconds of it was the least that sharing paid for.
func (s *scaler) worthSharing(linear bool) bool {
	work := int64(s.sb.Dx()) + int64(len(s.hz.contribs)) + int64(s.dw)*int64(len(s.vt.contribs))/int64(s.sb.Dy())
	least := int64(28000)
	switch {
	case s.gray && !s.deep:
		least = 80000
	case !s.gray && !s.deep && !linear && useSIMD && pipeline.IsOpaque(s.src):
		least = 46000
	}
	return work >= least || shareAll
}

// share sets the parts up when the pipeline has helpers and the rows are
// worth sharing (worthSharing): parts of at least 512 destination columns,
// each with a row of the source columns its columns take.
func (s *scaler) share(fpp int64, linear bool) error {
	parts := min(s.env.Helpers()+1, s.dw/512)
	if parts < 2 || !s.worthSharing(linear) {
		return nil
	}
	var need int64
	for p := 0; p < parts; p++ {
		x0, x1 := p*s.dw/parts, (p+1)*s.dw/parts
		s0, s1 := s.sb.Dx(), 0
		for x := x0; x < x1; x++ {
			if h := s.hz.sources[x]; h.i != h.j {
				s0 = min(s0, int(s.hz.contribs[h.i].coord))
				s1 = max(s1, int(s.hz.contribs[h.j-1].coord)+1)
			}
		}
		s0 = min(s0, s1)
		s.parts = append(s.parts, part{x0: x0, x1: x1, s0: s0, s1: s1})
		need += int64(s1-s0) * fpp
	}
	if err := s.env.Budget.Reserve(need, "resize rows of the parts"); err != nil {
		s.parts = nil
		return err
	}
	s.reserved += need
	for i := range s.parts {
		p := &s.parts[i]
		if s.gray {
			p.grow = make([]float64, p.s1-p.s0)
		} else {
			p.row = make([][4]float64, p.s1-p.s0)
		}
	}
	return nil
}

func (s *scaler) Env() *pipeline.Env      { return s.env }
func (s *scaler) Bounds() image.Rectangle { return image.Rect(0, 0, s.dw, s.dh) }
func (s *scaler) ColorModel() color.Model {
	switch {
	case s.gray && s.deep:
		return color.Gray16Model
	case s.gray:
		return color.GrayModel
	case s.deep:
		return color.RGBA64Model
	}
	return color.RGBAModel
}

// Opaque reports whether the result has no transparency. An opaque source
// stays opaque: the alpha sums differ from 1.0 only by float rounding, far
// less than the half step that would round to 254.
func (s *scaler) Opaque() bool { return pipeline.IsOpaque(s.src) }

func (s *scaler) Close() error {
	if s.reserved != 0 {
		s.env.Budget.Release(s.reserved)
		s.reserved = 0
	}
	if s.err == nil {
		s.err = errors.New("goimgtools: resize closed")
	}
	return s.src.Close()
}

// openRow opens the next destination row, starting at contribution k.
func (s *scaler) openRow(k int32) {
	o := open{k: k}
	switch {
	case s.gray && len(s.gfree) > 0:
		o.g = s.gfree[len(s.gfree)-1]
		s.gfree = s.gfree[:len(s.gfree)-1]
		clear(o.g)
	case s.gray:
		o.g = make([]float64, s.dw)
	case len(s.free) > 0:
		o.acc = s.free[len(s.free)-1]
		s.free = s.free[:len(s.free)-1]
		clear(o.acc)
	default:
		o.acc = make([][4]float64, s.dw)
	}
	s.opens = append(s.opens, o)
}

// feed scales source row s.sy horizontally and adds it to the open rows.
func (s *scaler) feed() error {
	y := int32(s.sy)
	used := s.gather && s.used[y]
	// Open the destination rows whose first contribution is at or before y.
	for d := s.dLo + len(s.opens); d < s.dh && !s.gather; d++ {
		if s.first[d] > y {
			break
		}
		s.openRow(s.vt.sources[d].i)
	}
	for i := range s.opens {
		o := &s.opens[i]
		if o.k < s.vt.sources[s.dLo+i].j && s.vt.contribs[o.k].coord == y {
			used = true
			break
		}
	}
	strip, err := s.rows.Row(s.sb.Min.Y + s.sy)
	if err != nil {
		return err
	}
	s.sy++
	if !used {
		return nil
	}
	if !s.started {
		s.started, s.constAlpha = true, s.gray || constAlpha(strip)
	}
	if sub, ok := strip.(subImager); ok && len(s.parts) > 0 {
		s.feedParts(sub, y)
		return nil
	}
	if s.gray {
		s.feedGray(strip, y)
		return nil
	}
	readRow(strip, s.sb.Min.Y+int(y), s.row)
	if s.lin != nil {
		s.lin.row(s.row)
	}

	// Horizontal pass: x/image's scaleX_*.
	row, tmp, ca := s.row, s.tmp, s.constAlpha
	if s.gather {
		tmp = s.ring[int(y)%len(s.ring)]
	}
	if useSIMD && len(tmp) > 0 && len(s.hz.contribs) > 0 {
		hpassSIMD(&tmp[0], &row[0], 0, &s.hz.sources[0], &s.hz.contribs[0], len(tmp), ca)
	} else {
		for x, h := range s.hz.sources {
			var pr, pg, pb, pa float64
			if ca {
				for _, c := range s.hz.contribs[h.i:h.j] {
					p := &row[c.coord]
					pr += float64(p[0] * c.weight)
					pg += float64(p[1] * c.weight)
					pb += float64(p[2] * c.weight)
				}
				tmp[x] = [4]float64{pr * h.invTotalWeightFFFF, pg * h.invTotalWeightFFFF, pb * h.invTotalWeightFFFF, 1}
			} else {
				for _, c := range s.hz.contribs[h.i:h.j] {
					p := &row[c.coord]
					pr += float64(p[0] * c.weight)
					pg += float64(p[1] * c.weight)
					pb += float64(p[2] * c.weight)
					pa += float64(p[3] * c.weight)
				}
				tmp[x] = [4]float64{pr * h.invTotalWeightFFFF, pg * h.invTotalWeightFFFF, pb * h.invTotalWeightFFFF, pa * h.invTotalWeightFFFF}
			}
		}
	}

	// Vertical pass, one source row's worth: the additions each destination
	// pixel receives arrive in the same order as in x/image's scaleY loop.
	for i := range s.opens {
		o := &s.opens[i]
		if o.k >= s.vt.sources[s.dLo+i].j {
			continue
		}
		c := s.vt.contribs[o.k]
		if c.coord != y {
			continue
		}
		o.k++
		w, acc := c.weight, o.acc[:len(tmp)]
		if useSIMD && len(tmp) > 0 {
			vpassSIMD(&acc[0], &tmp[0], len(tmp), w)
			continue
		}
		for x := range tmp {
			p, a := &tmp[x], &acc[x]
			a[0] += float64(p[0] * w)
			a[1] += float64(p[1] * w)
			a[2] += float64(p[2] * w)
			a[3] += float64(p[3] * w)
		}
	}
	return nil
}

// feedParts is feed with the destination columns shared out among the
// helpers: each part reads the source columns it takes and makes the sums
// of its columns. Every sum has the same terms, added in the same order,
// as in feed: the result is the same to the bit.
func (s *scaler) feedParts(strip subImager, y int32) {
	// The open rows that take this row, and their weights; their place in
	// the contributions moves on once, here.
	s.takers = s.takers[:0]
	for i := range s.opens {
		o := &s.opens[i]
		if o.k >= s.vt.sources[s.dLo+i].j {
			continue
		}
		c := s.vt.contribs[o.k]
		if c.coord != y {
			continue
		}
		o.k++
		if s.gray {
			o.pa += float64(1 * c.weight)
		}
		s.takers = append(s.takers, taker{o, c.weight})
	}
	ay := s.sb.Min.Y + int(y)
	x0 := strip.(image.Image).Bounds().Min.X
	stmp, gtmp := s.tmp, s.gtmp
	if s.gather && s.gray {
		gtmp = s.gring[int(y)%len(s.gring)]
	} else if s.gather {
		stmp = s.ring[int(y)%len(s.ring)]
	}
	s.env.Parallel(len(s.parts), func(k int) {
		p := &s.parts[k]
		if p.s1 <= p.s0 {
			return
		}
		m := strip.SubImage(image.Rect(x0+p.s0, ay, x0+p.s1, ay+1))
		if s.gray {
			readRowGray(m, ay, p.grow)
			if s.lin != nil {
				s.lin.grayRow(p.grow)
			}
			part := distrib{s.hz.sources[p.x0:p.x1], s.hz.contribs}
			part.acrossGray(gtmp[p.x0:p.x1], p.grow, p.s0)
			for _, t := range s.takers {
				acc, tmp := t.o.g[p.x0:p.x1], gtmp[p.x0:p.x1]
				if useSIMD && len(tmp) > 0 {
					vpassGraySIMD(&acc[0], &tmp[0], len(tmp), t.w)
					continue
				}
				for x, v := range tmp {
					acc[x] += float64(v * t.w)
				}
			}
			return
		}
		readRow(m, ay, p.row)
		if s.lin != nil {
			s.lin.row(p.row)
		}
		ca := s.constAlpha
		if useSIMD && p.x1 > p.x0 && len(s.hz.contribs) > 0 {
			hpassSIMD(&stmp[p.x0], &p.row[0], p.s0, &s.hz.sources[p.x0], &s.hz.contribs[0], p.x1-p.x0, ca)
		} else {
			for x := p.x0; x < p.x1; x++ {
				h := s.hz.sources[x]
				var pr, pg, pb, pa float64
				if ca {
					for _, c := range s.hz.contribs[h.i:h.j] {
						q := &p.row[int(c.coord)-p.s0]
						pr += float64(q[0] * c.weight)
						pg += float64(q[1] * c.weight)
						pb += float64(q[2] * c.weight)
					}
					stmp[x] = [4]float64{pr * h.invTotalWeightFFFF, pg * h.invTotalWeightFFFF, pb * h.invTotalWeightFFFF, 1}
				} else {
					for _, c := range s.hz.contribs[h.i:h.j] {
						q := &p.row[int(c.coord)-p.s0]
						pr += float64(q[0] * c.weight)
						pg += float64(q[1] * c.weight)
						pb += float64(q[2] * c.weight)
						pa += float64(q[3] * c.weight)
					}
					stmp[x] = [4]float64{pr * h.invTotalWeightFFFF, pg * h.invTotalWeightFFFF, pb * h.invTotalWeightFFFF, pa * h.invTotalWeightFFFF}
				}
			}
		}
		for _, t := range s.takers {
			acc, tmp := t.o.acc[p.x0:p.x1], stmp[p.x0:p.x1]
			if useSIMD && len(tmp) > 0 {
				vpassSIMD(&acc[0], &tmp[0], len(tmp), t.w)
				continue
			}
			for x := range tmp {
				q, a := &tmp[x], &acc[x]
				a[0] += float64(q[0] * t.w)
				a[1] += float64(q[1] * t.w)
				a[2] += float64(q[2] * t.w)
				a[3] += float64(q[3] * t.w)
			}
		}
	})
}

// acrossGray makes each of dst the weighted sum of the values of row it is
// made of, row starting at the source's column s0. Four sums go on side by
// side, each of its own terms in their order: one addition waits for the
// one before it in its sum only.
func (d *distrib) acrossGray(dst, row []float64, s0 int) {
	src := d.sources[:len(dst)]
	x := 0
	for ; x+4 <= len(src); x += 4 {
		h := src[x : x+4 : x+4]
		c0, c1 := d.contribs[h[0].i:h[0].j], d.contribs[h[1].i:h[1].j]
		c2, c3 := d.contribs[h[2].i:h[2].j], d.contribs[h[3].i:h[3].j]
		n := min(len(c0), len(c1), len(c2), len(c3))
		var p0, p1, p2, p3 float64
		a0, a1, a2, a3 := c0[:n], c1[:n], c2[:n], c3[:n]
		for k := range a0 {
			p0 += float64(row[int(a0[k].coord)-s0] * a0[k].weight)
			p1 += float64(row[int(a1[k].coord)-s0] * a1[k].weight)
			p2 += float64(row[int(a2[k].coord)-s0] * a2[k].weight)
			p3 += float64(row[int(a3[k].coord)-s0] * a3[k].weight)
		}
		out := dst[x : x+4 : x+4]
		out[0] = sumGray(p0, row, c0[n:], s0) * h[0].invTotalWeightFFFF
		out[1] = sumGray(p1, row, c1[n:], s0) * h[1].invTotalWeightFFFF
		out[2] = sumGray(p2, row, c2[n:], s0) * h[2].invTotalWeightFFFF
		out[3] = sumGray(p3, row, c3[n:], s0) * h[3].invTotalWeightFFFF
	}
	for ; x < len(src); x++ {
		h := src[x]
		dst[x] = sumGray(0, row, d.contribs[h.i:h.j], s0) * h.invTotalWeightFFFF
	}
}

// sumGray adds the terms cs to p.
func sumGray(p float64, row []float64, cs []contrib, s0 int) float64 {
	for _, c := range cs {
		p += float64(row[int(c.coord)-s0] * c.weight)
	}
	return p
}

// feedGray is the two passes of feed for one channel. Each sum is made
// of the same terms in the same order as the red channel of feed, and the
// alpha of the row is the sum feed makes for every pixel alike, so the
// results are the same to the last bit.
func (s *scaler) feedGray(strip image.Image, y int32) {
	readRowGray(strip, s.sb.Min.Y+int(y), s.grow)
	if s.lin != nil {
		s.lin.grayRow(s.grow)
	}
	row, tmp := s.grow, s.gtmp
	if s.gather {
		tmp = s.gring[int(y)%len(s.gring)]
	}
	s.hz.acrossGray(tmp, row, 0)
	for i := range s.opens {
		o := &s.opens[i]
		if o.k >= s.vt.sources[s.dLo+i].j {
			continue
		}
		c := s.vt.contribs[o.k]
		if c.coord != y {
			continue
		}
		o.k++
		w, acc := c.weight, o.g[:len(tmp)]
		if useSIMD && len(tmp) > 0 {
			vpassGraySIMD(&acc[0], &tmp[0], len(tmp), w)
		} else {
			for x, p := range tmp {
				acc[x] += float64(p * w)
			}
		}
		o.pa += float64(1 * w)
	}
}

// emit writes destination row s.dLo, the first open row, into dst.
func (s *scaler) emit(dst []uint8) {
	o := s.opens[0]
	s.put(dst, o.acc, o.g, o.pa)
	if s.gray {
		s.gfree = append(s.gfree, o.g)
	} else {
		s.free = append(s.free, o.acc)
	}
	copy(s.opens, s.opens[1:])
	s.opens = s.opens[:len(s.opens)-1]
	s.dLo++
}

// gatherRow sums destination row s.dLo from the kept source rows and writes
// it into dst: the terms of each sum in the order feed adds them.
func (s *scaler) gatherRow(dst []uint8) {
	v := s.vt.sources[s.dLo]
	cs := s.vt.contribs[v.i:v.j]
	var pa float64
	if s.gray {
		for _, c := range cs {
			pa += float64(1 * c.weight)
		}
	}
	s.at = s.at[:0]
	if !s.gray {
		for _, c := range cs {
			s.at = append(s.at, &s.ring[int(c.coord)%len(s.ring)][0])
		}
	}
	px := len(dst) / s.dw // bytes of a pixel
	// A run of pixels at a time, so that the sums stay in the cache.
	sum := func(part, x0, x1 int) {
		for ; x0 < x1; x0 += sumRun {
			n := min(sumRun, x1-x0)
			d := dst[px*x0 : px*(x0+n)]
			if s.gray {
				acc := s.gacc[part*sumRun:][:n]
				clear(acc)
				for _, c := range cs {
					tmp := s.gring[int(c.coord)%len(s.gring)][x0 : x0+n]
					if useSIMD {
						vpassGraySIMD(&acc[0], &tmp[0], n, c.weight)
						continue
					}
					for x, p := range tmp {
						acc[x] += float64(p * c.weight)
					}
				}
				s.put(d, nil, acc, pa)
				continue
			}
			acc := s.acc[part*sumRun:][:n]
			done := 0
			if useRowSIMD && len(cs) > 0 {
				if done = n &^ 3; done > 0 {
					sumsSIMD(&acc[0], &s.at[0], &cs[0], len(cs), x0, done)
				}
			}
			if done == n {
				s.put(d, acc, nil, pa)
				continue
			}
			rest := acc[done:]
			clear(rest)
			for _, c := range cs {
				tmp, w := s.ring[int(c.coord)%len(s.ring)][x0+done:x0+n], c.weight
				if useSIMD {
					vpassSIMD(&rest[0], &tmp[0], len(tmp), w)
					continue
				}
				for x := range tmp {
					p, a := &tmp[x], &rest[x]
					a[0] += float64(p[0] * w)
					a[1] += float64(p[1] * w)
					a[2] += float64(p[2] * w)
					a[3] += float64(p[3] * w)
				}
			}
			s.put(d, acc, nil, pa)
		}
	}
	if len(s.parts) > 0 {
		s.env.Parallel(len(s.parts), func(k int) { sum(k, s.parts[k].x0, s.parts[k].x1) })
	} else {
		sum(0, 0, s.dw)
	}
	s.dLo++
}

// put writes the sums of destination row s.dLo (x/image's scaleY_RGBA_Src)
// into dst: acc, or for a greyscale source g and the alpha pa.
func (s *scaler) put(dst []uint8, acc [][4]float64, g []float64, pa float64) {
	inv := s.vt.sources[s.dLo].invTotalWeight
	if s.gray {
		for x, pr := range g {
			if pr > pa {
				pr = pa
			}
			if s.lin != nil {
				dst[x] = s.lin.encode[ftou(pr*inv)]
				continue
			}
			if s.deep {
				v := ftou(pr * inv)
				dst[2*x], dst[2*x+1] = uint8(v>>8), uint8(v)
				continue
			}
			dst[x] = uint8(ftou(pr*inv) >> 8)
		}
		return
	}
	from := 0
	if useRowSIMD && !s.deep && s.lin == nil {
		if from = len(acc) &^ 3; from > 0 {
			putSIMD(&dst[0], &acc[0], from, inv)
		}
	}
	for x := from; x < len(acc); x++ {
		p := &acc[x]
		pr, pg, pb, pa := p[0], p[1], p[2], p[3]
		if pr > pa {
			pr = pa
		}
		if pg > pa {
			pg = pa
		}
		if pb > pa {
			pb = pa
		}
		if s.deep {
			d := dst[x*8 : x*8+8 : x*8+8]
			for c, v := range [4]float64{pr, pg, pb, pa} {
				u := ftou(v * inv)
				d[2*c], d[2*c+1] = uint8(u>>8), uint8(u)
			}
			continue
		}
		d := dst[x*4 : x*4+4 : x*4+4]
		if s.lin != nil {
			// The colour (divided by alpha) encoded again, then
			// multiplied by alpha as 16-bit levels are.
			a := ftou(pa * inv)
			if a == 0 {
				d[0], d[1], d[2], d[3] = 0, 0, 0, 0
				continue
			}
			k := 1 / pa
			for c, v := range [3]float64{pr, pg, pb} {
				d[c] = uint8(uint32(s.lin.encode[ftou(v*k)]) * 0x101 * uint32(a) / 0xffff >> 8)
			}
			d[3] = uint8(a >> 8)
			continue
		}
		d[0] = uint8(ftou(pr*inv) >> 8)
		d[1] = uint8(ftou(pg*inv) >> 8)
		d[2] = uint8(ftou(pb*inv) >> 8)
		d[3] = uint8(ftou(pa*inv) >> 8)
	}
}

func (s *scaler) Next() (image.Image, error) {
	if s.done {
		return nil, io.EOF
	}
	if s.err != nil {
		return nil, s.err
	}
	y0, y1 := s.dLo, min(s.dLo+s.n, s.dh)
	rect := image.Rect(0, y0, s.dw, y1)
	var strip image.Image
	var pix []uint8
	stride := s.dw * 4
	switch {
	case s.gray && s.deep:
		g := pipeline.Relabel(s.gband16, rect).(*image.Gray16)
		strip, pix, stride = g, g.Pix, g.Stride
	case s.gray:
		g := pipeline.Relabel(s.gband, rect).(*image.Gray)
		strip, pix, stride = g, g.Pix, g.Stride
	case s.deep:
		c := pipeline.Relabel(s.band64, rect).(*image.RGBA64)
		strip, pix, stride = c, c.Pix, c.Stride
	default:
		c := pipeline.Relabel(s.band, rect).(*image.RGBA)
		strip, pix, stride = c, c.Pix, c.Stride
	}
	rowBytes := s.dw * 4
	if s.gray {
		rowBytes = s.dw
	}
	if s.deep {
		rowBytes *= 2
	}
	for s.dLo < y1 {
		if s.gather {
			// The row can be summed once its last source row is in.
			if v := s.vt.sources[s.dLo]; v.i == v.j || int(s.vt.contribs[v.j-1].coord) < s.sy {
				off := (s.dLo - y0) * stride
				s.gatherRow(pix[off : off+rowBytes])
				continue
			}
		} else if len(s.opens) > 0 && s.opens[0].k >= s.vt.sources[s.dLo].j {
			// The first open row is complete once all its contributions are in.
			off := (s.dLo - y0) * stride
			s.emit(pix[off : off+rowBytes])
			continue
		}
		if s.sy >= s.sb.Dy() {
			if len(s.opens) == 0 { // a row with no contributions at the very end
				s.openRow(s.vt.sources[s.dLo].i)
				continue
			}
			s.err = errors.New("goimgtools: resize ran out of source rows")
			return nil, s.err
		}
		if err := s.feed(); err != nil {
			s.err = err
			return nil, err
		}
	}
	if y1 == s.dh {
		// Let the decoder verify the rest of its input before the last strip.
		if err := s.rows.Drain(); err != nil {
			s.err = err
			return nil, err
		}
		s.done = true
	}
	return strip, nil
}
