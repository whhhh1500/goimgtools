package vp8enc

// The loop filter level of each segment is chosen as libwebp's autofilter
// (cwebp -af; src/enc/filter_enc.c) chooses it: while the macroblocks are
// coded, the reconstruction of each is filtered at levels around the
// segment's starting level, and how like the source it then is, by SSIM,
// is added up per segment and level; each segment gets the level that came
// out best. Only the edges inside a macroblock are filtered, as libwebp
// does: those between macroblocks would need the neighbours below and to
// the right, not yet coded.
//
// The SSIM sums are integers, computed separably (the window weights are a
// product of the same weights across and down), which gives the same
// values as libwebp's sums over each window; each row's totals are added
// to the frame's in row order, so the levels do not depend on how many
// rows were coded at once.

import "github.com/whhhh1500/goimgtools/internal/webpstream/vp8"

const lfLevels = 64

// mbFilterBytes is the memory of measuring macroblocks, per row coded at
// once.
const mbFilterBytes = 3*384 + 3*200*4 + 3*100*4 + 256*4 + 100*8 + 384 + 4*lfLevels*8

// filterStats are SSIM totals per segment and loop filter level.
type filterStats [numSegments][lfLevels]float64

func (f *filterStats) add(o *filterStats) {
	for s := range f {
		for l := range f[s] {
			f[s][l] += o[s][l]
		}
	}
}

// best gives each segment the level whose total beats no filtering by the
// most, and by at least a hundred-thousandth (libwebp's
// VP8AdjustFilterStrength). A segment no macroblock was measured in keeps
// its level.
func (f *filterStats) best(segs []segment) {
	for s := range segs {
		if f[s][0] == 0 {
			continue
		}
		level, v := 0, 1.00001*f[s][0]
		for l := 1; l < lfLevels; l++ {
			if f[s][l] > v {
				level, v = l, f[s][l]
			}
		}
		segs[s].filter = level
	}
}

// mbFilter is the scratch of measuring a macroblock.
type mbFilter struct {
	rec, flt [384]uint8 // reconstruction, and it filtered: Y 16x16, U, V 8x8
	prev     [384]uint8 // the last filtered one measured
	src      [3]planeSums
	xy, yy   [100]uint32
	y        [100]uint32
	prod     [256]uint32
	ratio    [100]float64
	// For the AVX2 sums of a chroma plane: it and its source, set in a
	// 16x16 frame of zeros at row and column 3, and the sums of that.
	padA, padB   [256]uint8
	py, pyy, pxy [100]uint32
}

// sums sets y, yy and xy to the sums winSums makes of b, b*b and a*b over
// plane p (a and b n x n, n that of the plane), with AVX2.
func (m *mbFilter) sums(p int, a, b []uint8, y, yy, xy *[100]uint32) {
	if p == 0 {
		ssimSumsSIMD(&a[0], &b[0], y, yy, xy)
		return
	}
	for r := 0; r < 8; r++ {
		copy(m.padA[16*(r+3)+3:16*(r+3)+11], a[8*r:8*r+8])
		copy(m.padB[16*(r+3)+3:16*(r+3)+11], b[8*r:8*r+8])
	}
	ssimSumsSIMD(&m.padA[0], &m.padB[0], &m.py, &m.pyy, &m.pxy)
	// The windows at chroma centres 1..6 are those at 4..9 of the frame.
	for cy := 0; cy < 6; cy++ {
		copy(y[6*cy:6*cy+6], m.py[10*(cy+1)+1:])
		copy(yy[6*cy:6*cy+6], m.pyy[10*(cy+1)+1:])
		copy(xy[6*cy:6*cy+6], m.pxy[10*(cy+1)+1:])
	}
}

// planeSums are the weighted sums of the source over each window of a
// plane.
type planeSums struct {
	x, xx [100]uint32
	// Of each window: the square of x, and n*xx less it. (ssimRatiosSIMD goes
	// by where these are.)
	sq  [100]uint32
	dev [100]int64
}

func (s *planeSums) finish(w *[100]uint32) {
	for i, x := range s.x {
		s.sq[i] = x * x
		s.dev[i] = int64(s.xx[i])*int64(w[i]) - int64(s.sq[i])
	}
}

// windowWeights are the total weights of the windows of each plane: those
// near the edges of a chroma block lose the weights beyond it.
var windowWeights = func() (w [3][100]uint32) {
	for p, pl := range mbPlanes {
		k := 0
		for cy := pl.lo; cy < pl.hi; cy++ {
			for cx := pl.lo; cx < pl.hi; cx++ {
				w[p][k] = kernelSum(cx, pl.n) * kernelSum(cy, pl.n)
				k++
			}
		}
	}
	return w
}()

// planes: offset in rec, size, and the window centres lo..hi-1 (libwebp's
// GetMBSSIM: centres 3..12 in luma, 1..6 in chroma).
var mbPlanes = [3]struct{ off, n, lo, hi int }{{0, 16, 3, 13}, {256, 8, 1, 7}, {320, 8, 1, 7}}

var ssimK = [7]uint32{1, 2, 3, 4, 3, 2, 1}

// measure adds the SSIM of the macroblock, with the reconstruction in
// rec, at each level tried to the totals of segment seg.
func (m *mbFilter) measure(src *[384]uint8, sg *segment, seg int, st *filterStats) {
	for p, pl := range mbPlanes {
		s := &m.src[p]
		v := src[pl.off : pl.off+pl.n*pl.n]
		if useSIMD {
			m.sums(p, v, v, &s.x, &s.xx, &m.xy)
			s.finish(&windowWeights[p])
			continue
		}
		for i, x := range v {
			m.prod[i] = uint32(x)
		}
		winSums(m.prod[:len(v)], pl.n, s.x[:])
		for i, x := range v {
			m.prod[i] = uint32(x) * uint32(x)
		}
		winSums(m.prod[:len(v)], pl.n, s.xx[:])
		s.finish(&windowWeights[p])
	}
	base := m.ssim(src, &m.rec)
	st[seg][0] += base
	// Levels within the segment's quantizer index of its starting level,
	// four apart.
	level0, d := sg.filter, sg.q
	step := 1
	if 2*d >= 4 {
		step = 4
	}
	// A level that changes nothing, or the same as the level before, has
	// the same SSIM.
	last, lastV := false, 0.0
	for l := level0 - d; l <= level0+d; l += step {
		if l <= 0 || l >= lfLevels {
			continue
		}
		m.flt = m.rec
		switch {
		case !filterInner(&m.flt, l):
			st[seg][l] += base
			last = false
		case last && m.flt == m.prev:
			st[seg][l] += lastV
		default:
			lastV = m.ssim(src, &m.flt)
			st[seg][l] += lastV
			m.prev, last = m.flt, true
		}
	}
}

// ssim sums the SSIM of every window of the three planes of rec against
// src (whose own sums are in m.src).
func (m *mbFilter) ssim(src, rec *[384]uint8) float64 {
	total := 0.0
	for p, pl := range mbPlanes {
		s := &m.src[p]
		a := src[pl.off : pl.off+pl.n*pl.n]
		b := rec[pl.off : pl.off+pl.n*pl.n]
		n2 := len(a)
		if useSIMD {
			m.sums(p, a, b, &m.y, &m.yy, &m.xy)
		} else {
			for i, y := range b {
				m.prod[i] = uint32(y)
			}
			winSums(m.prod[:n2], pl.n, m.y[:])
			for i, y := range b {
				m.prod[i] = uint32(y) * uint32(y)
			}
			winSums(m.prod[:n2], pl.n, m.yy[:])
			for i, y := range b {
				m.prod[i] = uint32(y) * uint32(a[i])
			}
			winSums(m.prod[:n2], pl.n, m.xy[:])
		}
		k := (pl.hi - pl.lo) * (pl.hi - pl.lo)
		w := &windowWeights[p]
		if useRatioSIMD {
			ssimRatiosSIMD(&m.ratio, k, s, &m.y, &m.yy, &m.xy, w)
			for _, v := range m.ratio[:k] {
				total += v
			}
			continue
		}
		for i := 0; i < k; i++ {
			// libwebp's SSIMCalculation, what depends on the source alone
			// worked out before; the products stay below 2^63.
			n, xm, ym := int64(w[i]), int64(s.x[i]), int64(m.y[i])
			n2, xmxm, ymym := n*n, int64(s.sq[i]), ym*ym
			if xmxm+ymym < 64*n2 {
				total++ // too dark to matter
				continue
			}
			xmym := xm * ym
			sxy := int64(m.xy[i])*n - xmym
			syy := int64(m.yy[i])*n - ymym
			num := (2*xmym + 20*n2) * ((2*max(sxy, 0) + 60*n2) >> 8)
			den := (xmxm + ymym + 20*n2) * ((s.dev[i] + syy + 60*n2) >> 8)
			total += float64(num) / float64(den)
		}
	}
	return total
}

// kernelSum is the sum of the weights of a window centred at c that lie
// within 0..n-1.
func kernelSum(c, n int) uint32 {
	var s uint32
	for d := max(0, c-3); d <= min(n-1, c+3); d++ {
		s += ssimK[d-c+3]
	}
	return s
}

// winSums sums plane v (n x n, n being 16 or 8) under the window weights
// for each centre (cx, cy) in the plane's lo..hi-1, the weights beyond the
// plane left out, into out row by row: across each row, then down each
// column of that. The weights 1, 2, 3, 4, 3, 2, 1 are four boxes of four,
// one after the other, so each pass takes running sums of four twice. The
// sums are those of libwebp's windows.
func winSums(v []uint32, n int, out []uint32) {
	if n == 16 {
		winSums16((*[256]uint32)(v), (*[100]uint32)(out))
	} else {
		winSums8((*[64]uint32)(v), (*[36]uint32)(out))
	}
}

// winSums16 is winSums for luma: the windows at centres 3..12 lie inside.
func winSums16(v *[256]uint32, out *[100]uint32) {
	var t [10][16]uint32 // t[cx][row]
	var row [10]uint32
	for r := 0; r < 16; r++ {
		win16((*[16]uint32)(v[r*16:r*16+16]), &row)
		for cx, x := range row {
			t[cx][r] = x
		}
	}
	for cx := range t {
		win16(&t[cx], &row)
		for cy, x := range row {
			out[cy*10+cx] = x
		}
	}
}

// win16 sums v under the weights at the centres 3..12.
func win16(v *[16]uint32, out *[10]uint32) {
	var b [13]uint32 // b[i] = v[i] + ... + v[i+3]
	s := v[0] + v[1] + v[2] + v[3]
	b[0] = s
	for i := 1; i < 13; i++ {
		s += v[i+3] - v[i-1]
		b[i] = s
	}
	s = b[0] + b[1] + b[2] + b[3]
	out[0] = s
	for k := 1; k < 10; k++ {
		s += b[k+3] - b[k-1]
		out[k] = s
	}
}

// winSums8 is winSums for chroma: centres 1..6, the windows clipped.
func winSums8(v *[64]uint32, out *[36]uint32) {
	var t [6][8]uint32 // t[cx][row]
	var row [6]uint32
	for r := 0; r < 8; r++ {
		win8((*[8]uint32)(v[r*8:r*8+8]), &row)
		for cx, x := range row {
			t[cx][r] = x
		}
	}
	for cx := range t {
		win8(&t[cx], &row)
		for cy, x := range row {
			out[cy*6+cx] = x
		}
	}
}

// win8 sums v, three zeros on either side, under the weights at the
// centres 1..6.
func win8(v *[8]uint32, out *[6]uint32) {
	var p [14]uint32
	copy(p[3:11], v[:])
	var b [10]uint32 // b[i] = p[i] + ... + p[i+3]; the windows use 1..9
	s := p[1] + p[2] + p[3] + p[4]
	b[1] = s
	for i := 2; i < 10; i++ {
		s += p[i+3] - p[i-1]
		b[i] = s
	}
	s = b[1] + b[2] + b[3] + b[4]
	out[0] = s
	for k := 1; k < 6; k++ {
		s += b[k+4] - b[k]
		out[k] = s
	}
}

// filterInner applies the normal loop filter at level (sharpness 0) to
// the edges inside the macroblock in b, as a decoder does, and reports
// whether any sample changed.
func filterInner(b *[384]uint8, level int) bool {
	ilevel := max(level, 1)
	thresh2 := 2*(2*level+ilevel) + 1
	hev := 0
	if level >= 40 {
		hev = 2
	} else if level >= 15 {
		hev = 1
	}
	if vp8.SIMD {
		// The decoder's filter of inner edges: its threshold on
		// 2|p0-q0| + |p1-q1|/2 is that on 4|p0-q0| + |p1-q1| here.
		before := *b
		l := 2*level + ilevel
		for x := 4; x < 16; x += 4 {
			vp8.InnerV(&b[x], &b[x+8*16], 16, l, ilevel, hev)
		}
		vp8.InnerV(&b[256+4], &b[320+4], 8, l, ilevel, hev)
		for y := 4; y < 16; y += 4 {
			vp8.InnerH(&b[16*y], &b[16*y+8], 16, l, ilevel, hev)
		}
		vp8.InnerH(&b[256+32], &b[320+32], 8, l, ilevel, hev)
		return *b != before
	}
	changed := false
	// Across the vertical edges, then the horizontal ones.
	for x := 4; x < 16; x += 4 {
		changed = loop24(b[:256], x, 1, 16, 16, thresh2, ilevel, hev) || changed
	}
	changed = loop24(b[256:320], 4, 1, 8, 8, thresh2, ilevel, hev) || changed
	changed = loop24(b[320:], 4, 1, 8, 8, thresh2, ilevel, hev) || changed
	for y := 4; y < 16; y += 4 {
		changed = loop24(b[:256], 16*y, 16, 1, 16, thresh2, ilevel, hev) || changed
	}
	changed = loop24(b[256:320], 32, 8, 1, 8, thresh2, ilevel, hev) || changed
	changed = loop24(b[320:], 32, 8, 1, 8, thresh2, ilevel, hev) || changed
	return changed
}

// loop24 filters size positions along an edge (libwebp's FilterLoop24):
// p is the first sample after the edge, hs the step across it, vs the
// step along it.
func loop24(b []uint8, p, hs, vs, size, thresh2, ilevel, hev int) bool {
	changed := false
	for ; size > 0; size, p = size-1, p+vs {
		p3, p2, p1, p0 := int(b[p-4*hs]), int(b[p-3*hs]), int(b[p-2*hs]), int(b[p-hs])
		q0, q1, q2, q3 := int(b[p]), int(b[p+hs]), int(b[p+2*hs]), int(b[p+3*hs])
		if 4*abs(p0-q0)+abs(p1-q1) > thresh2 {
			continue
		}
		if abs(p3-p2) > ilevel || abs(p2-p1) > ilevel || abs(p1-p0) > ilevel ||
			abs(q3-q2) > ilevel || abs(q2-q1) > ilevel || abs(q1-q0) > ilevel {
			continue
		}
		if abs(p1-p0) > hev || abs(q1-q0) > hev {
			a := 3*(q0-p0) + sclip1(p1-q1)
			a1, a2 := sclip2((a+4)>>3), sclip2((a+3)>>3)
			b[p-hs], b[p] = clip1(p0+a2), clip1(q0-a1)
		} else {
			a := 3 * (q0 - p0)
			a1, a2 := sclip2((a+4)>>3), sclip2((a+3)>>3)
			a3 := (a1 + 1) >> 1
			b[p-2*hs], b[p-hs], b[p], b[p+hs] = clip1(p1+a3), clip1(p0+a2), clip1(q0-a1), clip1(q1-a3)
		}
		changed = changed || b[p-hs] != uint8(p0) || b[p] != uint8(q0) || b[p-2*hs] != uint8(p1) || b[p+hs] != uint8(q1)
	}
	return changed
}

func sclip1(v int) int  { return min(max(v, -128), 127) }
func sclip2(v int) int  { return min(max(v, -16), 15) }
func clip1(v int) uint8 { return uint8(min(max(v, 0), 255)) }
