package watermark

import "errors"

// The fast mark: tiles of 128 x 128 pixels whatever the picture's size, the
// blind mark's of chips of 2 pixels, so that a reader need not look for
// their size and angle (FastReader). It does not survive resizing or
// turning. Both ends hold little: the marker five rows of the picture and
// whole-number sums down their columns, carried from row to row.

const (
	// fastSide is the side of a fast mark's tile in pixels.
	fastSide = 2 * N
	// fastRadius is that of the window the mask is taken over.
	fastRadius = 2
	fastWindow = 2*fastRadius + 1
	// FastRows is how many rows below a row must be given to mark it.
	FastRows = fastRadius
)

// FastMarker is what the parts of a picture are marked with (Part).
type FastMarker struct {
	w, h int
	tile [N * N]float32
	amp  fastAmp
}

// fastAmp is the mark's amplitude where the picture is busy, and how much
// more that is than where it is flat.
type fastAmp struct{ busy, span float32 }

// NewFastMarker prepares the fast mark of payload (1 to MaxPayload bytes)
// with the key for an image of w x h pixels. strength is as in Options.
func NewFastMarker(payload []byte, k Key, strength float64, w, h int) (*FastMarker, error) {
	if len(payload) < 1 || len(payload) > MaxPayload {
		return nil, errors.New("the mark must be 1 to 32 bytes")
	}
	if strength == 0 {
		strength = 1
	}
	if !(strength > 0 && strength <= 16) {
		return nil, errors.New("strength must be above 0 and at most 16")
	}
	set := kinds[Blind]
	m := &FastMarker{w: w, h: h, amp: fastAmp{
		busy: float32(float64(strength * set.busy)), span: float32(float64(strength * (set.busy - set.flat)))}}
	buf := make([]float64, tileRoom)
	p := new(patterns)
	p.draw(k, buf)
	for i, v := range tile(p, payload, k, buf) {
		m.tile[i] = float32(v)
	}
	return m, nil
}

// field is row y of the mark over fastSide columns, which repeat: bilinear
// between the chips' centres.
func (m *FastMarker) field(y int, f *[fastSide]float32) {
	var g [N]float32
	c, fy := (y+fastSide-1)/2%N, 0.75-float32(0.5*float32(y&1))
	a, b := m.tile[c*N:][:N], m.tile[(c+1)%N*N:][:N]
	for i := range g {
		g[i] = float32(a[i]*(1-fy)) + float32(b[i]*fy)
	}
	for i := range g {
		l, r := g[(i+N-1)%N], g[(i+1)%N]
		f[2*i] = float32(0.25*l) + float32(0.75*g[i])
		f[2*i+1] = float32(0.75*g[i]) + float32(0.25*r)
	}
}

// FastPart marks the columns x0 to x1 of a picture, its rows in order. The
// parts of a picture may be marked at the same time.
type FastPart struct {
	m      *FastMarker
	x0, x1 int
	a      int     // the first column held
	n      int     // how many
	ring   []uint8 // their last fastWindow rows
	// The window's rows summed down each column, from fastRadius left of
	// x0 to as many right of x1 (past the picture's edges, copies of the
	// edge): eight times the luma, its square, the darkest and the
	// brightest channel.
	sum, lo, hi []uint16
	sum2        []uint32
	have, y     int // rows given, rows marked
	f           [fastSide]float32
}

// FastPartBytes is the storage of a part of w columns.
func FastPartBytes(w int) int64 {
	c := int64(w + 2*fastRadius)
	return c*(4*fastWindow+4+3*2) + 1<<10
}

// Part is the part from column x0 (a multiple of 128) up to x1.
func (m *FastMarker) Part(x0, x1 int) *FastPart {
	p := &FastPart{m: m, x0: x0, x1: x1, a: max(0, x0-fastRadius)}
	p.n = min(m.w, x1+fastRadius) - p.a
	p.ring = make([]uint8, fastWindow*4*p.n)
	c := x1 - x0 + 2*fastRadius
	u := make([]uint16, 3*c)
	p.sum, p.lo, p.hi, p.sum2 = u[:c:c], u[c:2*c:2*c], u[2*c:], make([]uint32, c)
	return p
}

// row is what is held of row y.
func (p *FastPart) row(y int) []uint8 {
	return p.ring[y%fastWindow*4*p.n:][: 4*p.n : 4*p.n]
}

// swap takes the row old out of the sums and puts in in.
func (p *FastPart) swap(old, in []uint8) {
	at := p.a - (p.x0 - fastRadius) // of the first column held
	sum, lo, hi, sum2 := p.sum[at:][:p.n], p.lo[at:][:p.n], p.hi[at:][:p.n], p.sum2[at:][:p.n]
	from := 0
	if n := p.n &^ 7; useSIMD && n > 0 {
		swapSIMD(&sum[0], &lo[0], &hi[0], &sum2[0], &old[0], &in[0], n)
		from = n
	}
	for x := from; x < p.n; x++ {
		o, i := old[4*x:4*x+3:4*x+3], in[4*x:4*x+3:4*x+3]
		v, u := luma8(o[0], o[1], o[2]), luma8(i[0], i[1], i[2])
		sum[x] += uint16(u - v)
		sum2[x] += u*u - v*v
		lo[x] += uint16(min(i[0], i[1], i[2])) - uint16(min(o[0], o[1], o[2]))
		hi[x] += uint16(max(i[0], i[1], i[2])) - uint16(max(o[0], o[1], o[2]))
	}
	// Past the picture's edges, copies.
	for i := range at {
		p.sum[i], p.lo[i], p.hi[i], p.sum2[i] = sum[0], lo[0], hi[0], sum2[0]
	}
	for i := at + p.n; i < len(p.sum); i++ {
		p.sum[i], p.lo[i], p.hi[i], p.sum2[i] = sum[p.n-1], lo[p.n-1], hi[p.n-1], sum2[p.n-1]
	}
}

// luma8 is eight times the luma, rounded: 0 to 2040.
func luma8(r, g, b uint8) uint32 {
	return (38*uint32(r) + 75*uint32(g) + 15*uint32(b) + 8) >> 4
}

// Rows takes the next rows of the picture (its whole width, n rows of NRGBA
// stride bytes apart) and marks as many as it can below row until, into
// dst, whose first row is row from (dstStride bytes apart). A row can be
// marked once FastRows more are given, or the last. The rows from on to
// until must be marked before rows past until+FastRows are given.
func (p *FastPart) Rows(src []uint8, stride, n int, dst []uint8, dstStride, from, until int) {
	h := p.m.h
	p.mark(dst, dstStride, from, until)
	for i := range n {
		in := src[i*stride+4*p.a:][:4*p.n]
		y := p.have
		// The row that leaves the window: none has while the place of the
		// window's last row is still empty.
		old := p.row(max(0, y-fastWindow))
		if y < fastWindow-fastRadius {
			old = p.row(fastWindow - 1)
		}
		p.swap(old, in)
		if y == 0 { // the rows above the picture are copies of it
			for range fastRadius {
				p.swap(old, in)
			}
		}
		copy(p.row(y), in)
		p.have++
		if p.have == h { // and those below of the last
			for i := y; i < fastRadius; i++ {
				p.swap(p.row(fastWindow-1), in)
			}
		}
		p.mark(dst, dstStride, from, until)
	}
}

// mark marks the rows that can be, below until.
func (p *FastPart) mark(dst []uint8, stride, from, until int) {
	m := p.m
	for p.y < until && p.have > min(p.y+fastRadius, m.h-1) {
		m.field(p.y, &p.f)
		px, out := p.row(p.y)[4*(p.x0-p.a):], dst[(p.y-from)*stride:]
		for x := p.x0; x < p.x1; x += fastSide {
			i, n := x-p.x0, min(fastSide, p.x1-x)
			m.amp.run(out[4*x:][:4*n], px[4*i:][:4*n], p.sum[i:][:n+4], p.lo[i:][:n+4], p.hi[i:][:n+4], p.sum2[i:][:n+4], &p.f)
		}
		p.y++
		// The window goes on past the last row over copies of it.
		if p.have == m.h && p.y < m.h && p.y+fastRadius >= m.h {
			p.swap(p.row(max(0, p.y-fastRadius-1)), p.row(m.h-1))
		}
	}
}

// run marks up to fastSide pixels of src into dst, as Marker's rows are (see
// markRun): sum, lo, hi and sum2 are the columns' from fastRadius before the
// first to as many after the last. What is added to a pixel is rounded once
// for its three channels.
func (a *fastAmp) run(dst, src []uint8, sum, lo, hi []uint16, sum2 []uint32, f *[fastSide]float32) {
	const n = fastWindow * fastWindow
	from := 0
	if c := len(src) / 4 &^ 7; useSIMD && c > 0 {
		fastMarkSIMD(&dst[0], &src[0], &sum[0], &lo[0], &hi[0], &sum2[0], &f[0], a, c)
		from = c
	}
	for x := from; x < len(src)/4; x++ {
		c := sum[x : x+5 : x+5]
		s := uint32(c[0]) + uint32(c[1]) + uint32(c[2]) + uint32(c[3]) + uint32(c[4])
		q := sum2[x : x+5 : x+5]
		s2 := q[0] + q[1] + q[2] + q[3] + q[4]
		c = lo[x : x+5 : x+5]
		l := uint32(c[0]) + uint32(c[1]) + uint32(c[2]) + uint32(c[3]) + uint32(c[4])
		c = hi[x : x+5 : x+5]
		h := uint32(c[0]) + uint32(c[1]) + uint32(c[2]) + uint32(c[3]) + uint32(c[4])
		// The variance, n*n*64 times it in whole numbers (below 2^31).
		v := float32(int32(n*s2-s*s)) * (1.0 / (n * n * 64))
		amp := a.busy - a.span/(1+float32(v*nvfTheta))
		mlo, top := float32(float32(int32(l))*(1.0/n)), 255-float32(float32(int32(h))*(1.0/n))
		share := 0.5 + 0.5/(1+float32(v*(1/shiftTexture)))
		shift := float32(share * (max(0, amp-mlo) - max(0, amp-top)))
		room := min(mlo+shift, top-shift)
		amp = min(amp, max(0, room)+0.3)
		// Rounded down after adding a half, from above 0.
		d := int32(float32(shift+float32(amp*f[x]))+1024.5) - 1024
		p, o := src[4*x:4*x+4:4*x+4], dst[4*x:4*x+4:4*x+4]
		o[0] = uint8(max(0, min(255, int32(p[0])+d)))
		o[1] = uint8(max(0, min(255, int32(p[1])+d)))
		o[2] = uint8(max(0, min(255, int32(p[2])+d)))
		o[3] = p[3]
	}
}
