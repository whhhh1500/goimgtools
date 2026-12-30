package watermark

import (
	"errors"
	"math"
	"unsafe"
)

// Kind is what the mark is made to survive.
type Kind int

const (
	// Blind survives what happens to a file: re-encoding, resizing,
	// cropping, turning, brightness and contrast, screenshots.
	Blind Kind = iota
	// Screen also survives a photograph of a screen showing the picture:
	// larger chips, which a camera's lens keeps, and a stronger mark.
	Screen
	// Fast is made and read by FastMarker and FastReader.
	Fast
)

// The settings of each kind: the default number of tiles along the shorter
// side, the smallest chip in pixels, and the mark's amplitude in levels
// (0 to 255) where the picture is flat and where it is busy, at Strength 1.
// The amplitudes make each kind at Strength 1 about as visible by
// SSIMULACRA2 as it was before the sync pattern and the payload were tilted
// to the higher frequencies (0.84375 and 3.375, 1.665 and 6.66; see
// shapeWeight), which those were with the tile of 40% reference (0.75 and
// 3, 1.5 and 6; see wRef). The reference moved up to 12 to 21 cycles
// (refMin) left the blind mark about as visible and the screen mark less.
// The tile evened (evenEnergy) is less visible as strong: the amplitudes
// are 2.5% higher to be as visible by SSIMULACRA2 as before (0.9703125 and
// 3.88125, 1.8315 and 7.326). (Measured with 3 keys on the 24 Kodak
// photographs after the 18 attacks made with Pillow: 1236 readings of 1296
// against 1234, SSIMULACRA2 77.8 against 77.9, butteraugli 2.57 against
// 2.81; as strong as before, 1230, crops to 40% 51 against 55: the
// reference loses 0.4 dB of its share.) Evened at the coarser scale too
// (evenLow), they are 3% higher again (0.9945703125 and 3.97828125,
// 1.8772875 and 7.50915 before).
// (Measured for Blind: chips of at least 2.5 or 3 pixels, which JPEG and
// WebP keep better, leave small pictures too few tiles and read less
// over all. As visible by SSIMULACRA2, less where flat and more where busy
// reads about 5% more after JPEG and WebP but is more visible by
// butteraugli; more only where strongly textured reads less. The just
// noticeable difference of Wu et al., as Meta's PixelSeal weighs its mark
// by (more in dark places and along edges), read less on the 24 Kodak
// photographs after the 22 attacks, about as visible: 294 of 528 against
// 330 at SSIMULACRA2 86, 400 against 430 at 77.)
var kinds = [...]struct {
	density, minChip, flat, busy float64
}{
	Blind:  {density: 4, minChip: 2, flat: 1.024407421875, busy: 4.0976296875},
	Screen: {density: 4, minChip: 3, flat: 1.933606125, busy: 7.7344245},
}

// Options are the settings of a mark.
type Options struct {
	Kind     Kind
	Strength float64 // 0 means 1
	Density  float64 // tiles along the shorter side; 0 means the kind's
	// Texture is the picture's texture (TextureMeter), where NeedsTexture
	// says it is wanted; 0 when not measured.
	Texture float64
}

// MaxDensity is the most tiles along the shorter side.
const MaxDensity = 16

// smallSide is the shorter side below which the blind mark's chips go
// down to a pixel, where they would otherwise be the smallest of the kind
// and the picture is busy enough (fineTexture): chips of 2 pixels leave
// such a picture two tiles or fewer each way, too few to read even
// untouched. (Measured on the Kodak pictures made
// smaller, of 24, untouched / JPEG 80 / WebP 80: at 384 x 256 16, 16, 13
// against 24, 24, 24; at 256 x 171 7, 5, 0 against 24, 21, 22; at 448 x
// 299 21, 22, 17 against 24, 24, 24. Chips of 1.25 or 1.5 pixels, fewer
// tiles, read less; chips of a little over 1, as the density gives, read
// less after JPEG 50. From a shorter side of 300 up chips of a pixel read
// more after JPEG and WebP and crops but nothing once the picture is
// halved: 640 x 360 with 3 keys, 243 of 330 against 245.)
const smallSide = 300

// Marker adds a mark to the rows of an image of a given size.
type Marker struct {
	w, h       int
	chip       float64
	r          int // the radius of the window the mask is taken over
	flat, busy float64
	tile       []float64
	cx0        []int32 // per column: the chip to the left of the pixel's centre
	cfx        []float64
}

// NewMarker prepares the mark of payload (1 to MaxPayload bytes) with the
// key for an image of w x h pixels.
func NewMarker(payload []byte, k Key, o Options, w, h int) (*Marker, error) {
	if len(payload) < 1 || len(payload) > MaxPayload {
		return nil, errors.New("the mark must be 1 to 32 bytes")
	}
	if o.Kind == Fast {
		return nil, errors.New("FastMarker makes this kind of mark")
	}
	if int(o.Kind) < 0 || int(o.Kind) >= len(kinds) {
		return nil, errors.New("unknown kind of mark")
	}
	set := kinds[o.Kind]
	strength := o.Strength
	if strength == 0 {
		strength = 1
	}
	if !(strength > 0 && strength <= 16) {
		return nil, errors.New("strength must be above 0 and at most 16")
	}
	density := o.Density
	if density == 0 {
		density = set.density
	}
	if !(density >= 1 && density <= MaxDensity) {
		return nil, errors.New("density must be 1 to 16")
	}
	m := &Marker{w: w, h: h, flat: float64(strength * set.flat), busy: float64(strength * set.busy),
		tile: tile(newPatterns(k), payload, k, make([]float64, tileRoom))}
	m.chip = float64(min(w, h)) / float64(density*N)
	if m.chip < set.minChip {
		m.chip = set.minChip
		if o.Kind == Blind && min(w, h) < smallSide && o.Texture >= fineTexture {
			m.chip = 1
		}
	}
	m.r = max(1, int(math.Round(m.chip)))
	m.cx0 = make([]int32, w)
	m.cfx = make([]float64, w)
	for x := range w {
		c := (float64(x)+0.5)/m.chip - 0.5
		f := math.Floor(c)
		m.cx0[x] = int32(mod(int(f), N))
		m.cfx[x] = c - f
	}
	return m, nil
}

// Radius is the number of rows above and below a row that Row needs.
func (m *Marker) Radius() int { return m.r }

// rowScratch is a row's working storage: the window's column sums, and
// what is kept of the window's rows from one row to the next (NewRowKept).
type rowScratch struct {
	sum, sum2, lo, hi []float64
	kept              *keptRows
	// The field at every column for two rows of chips, chips (see across).
	fields [2][]float64
	chips  [2]int
	run    markRun
	rowPtr []*float64
}

// keptRows is what the column sums of a window are made from, held for
// each source row while a window has it: the row's luma, and its darkest
// and brightest channel. The luma is summed from there for every row (in
// the window's order, which the sum's last bits depend on); the darkest
// and brightest channel are whole numbers, so their sums down the columns
// are carried from one row to the next.
type keptRows struct {
	tag      []int       // the source row each place holds (place = row % len), -1 none
	l        [][]float64 // luma
	mn, mx   [][]uint8   // the darkest and the brightest channel
	clo, chi []uint32    // mn and mx summed down the window of row at
	at       int         // -1: of no row
	rows     [][]float64 // the luma rows of the window, in its order
	place    []int       // and where they are held
}

// NewRow returns a function that marks row y of NRGBA pixels: win holds
// the rows y-Radius to y+Radius (repeated past the edges), dst receives
// the marked row. One function for each goroutine.
func (m *Marker) NewRow() func(y int, win [][]uint8, dst []uint8) {
	s := m.newScratch(false)
	return func(y int, win [][]uint8, dst []uint8) { m.row(s, y, win, dst) }
}

// KeptBytes is the size of what a function of NewRowKept holds besides
// what one of NewRow does.
func (m *Marker) KeptBytes() int64 {
	return int64(2*m.r+1)*int64(m.w)*(8+2) + 2*4*int64(m.w)
}

// NewRowKept is NewRow with the same rows to the byte, made faster where
// the rows are asked for in order or nearly (a few skipped, as when
// several goroutines share out the rows of a strip): each source row's
// part in the column sums is worked out once and kept while the window has
// it, KeptBytes in all, where NewRow works it out again for every row of
// the window (2 Radius + 1 times). win must be as NewRow describes it.
func (m *Marker) NewRowKept() func(y int, win [][]uint8, dst []uint8) {
	s := m.newScratch(true)
	return func(y int, win [][]uint8, dst []uint8) { m.row(s, y, win, dst) }
}

// newScratch is the working storage of a row function, with what is kept
// of the window's rows if kept.
func (m *Marker) newScratch(kept bool) *rowScratch {
	s := &rowScratch{sum: make([]float64, m.w), sum2: make([]float64, m.w), lo: make([]float64, m.w), hi: make([]float64, m.w)}
	if !kept {
		return s
	}
	n := 2*m.r + 1
	k := &keptRows{tag: make([]int, n), l: make([][]float64, n), mn: make([][]uint8, n), mx: make([][]uint8, n),
		clo: make([]uint32, m.w), chi: make([]uint32, m.w), at: -1, rows: make([][]float64, n), place: make([]int, n)}
	flat, bytes := make([]float64, n*m.w), make([]uint8, 2*n*m.w)
	for i := range n {
		k.tag[i] = -1
		k.l[i] = flat[i*m.w:][:m.w:m.w]
		k.mn[i], k.mx[i] = bytes[2*i*m.w:][:m.w:m.w], bytes[(2*i+1)*m.w:][:m.w:m.w]
	}
	s.kept = k
	return s
}

const nvfTheta = 75.0 / 400.0 // the noise visibility function's theta

// shiftTexture is the variance of the picture around a place (levels
// squared) at which a place near white or black is moved away from the end
// by three quarters of what the mark needs; flat, by all of it, busy, by
// half. Moved alike, the bright parts of a photograph darkened with their
// texture, which butteraugli found first in 5 of the 24 Kodak photographs.
// (Measured with 3 keys on the 24 Kodak photographs after the 18 attacks
// made with Pillow, at Strength 0.75: butteraugli 1.78 against 1.86,
// SSIMULACRA2 84.1 against 84.0, 1217 readings of 1296 against 1218; on the
// 5 pictures of the first set after the 22 attacks made with this package,
// 281 of 330 against 280, the screen mark 295 against 296 and less visible,
// SSIMULACRA2 52.8 against 51.4. Every place moved by half lost the mostly
// white screenshot after JPEG 70: 275 against 280.)
const shiftTexture = 4.0

// columns sums down each column of the window: luma, its square, the
// darkest and the brightest channel (whole numbers, summed as such).
func (m *Marker) columns(s *rowScratch, win [][]uint8) {
	for x := range m.w {
		var sum, sum2 float64
		var lo, hi uint32
		for _, row := range win {
			p := row[4*x : 4*x+3 : 4*x+3]
			cr, cg, cb := float64(p[0]), float64(p[1]), float64(p[2])
			l := float64(0.299*cr) + float64(0.587*cg) + float64(0.114*cb)
			sum += l
			sum2 += float64(l * l)
			lo += uint32(min(p[0], p[1], p[2]))
			hi += uint32(max(p[0], p[1], p[2]))
		}
		s.sum[x], s.sum2[x], s.lo[x], s.hi[x] = sum, sum2, float64(lo), float64(hi)
	}
}

// lumaRow is the luma of each pixel of px, and its darkest and brightest
// channel.
func lumaRow(l []float64, mn, mx, px []uint8) {
	w := len(l)
	mn, mx, px = mn[:w], mx[:w], px[:4*w]
	x := 0
	if n := w &^ 7; useSIMD && n > 0 {
		lumaSIMD(&l[0], &mn[0], &mx[0], &px[0], n)
		x = n
	}
	for ; x < w; x++ {
		q := px[4*x : 4*x+3 : 4*x+3]
		cr, cg, cb := float64(q[0]), float64(q[1]), float64(q[2])
		l[x] = float64(0.299*cr) + float64(0.587*cg) + float64(0.114*cb)
		mn[x], mx[x] = min(q[0], q[1], q[2]), max(q[0], q[1], q[2])
	}
}

// addBytes adds b to acc, or takes it away.
func addBytes(acc []uint32, b []uint8, less bool) {
	b = b[:len(acc)]
	x := 0
	if n := len(acc) &^ 7; useSIMD && n > 0 {
		addBytesSIMD(&acc[0], &b[0], n, less)
		x = n
	}
	if less {
		for ; x < len(acc); x++ {
			acc[x] -= uint32(b[x])
		}
		return
	}
	for ; x < len(acc); x++ {
		acc[x] += uint32(b[x])
	}
}

// columnsKept is columns for the window of row y, from what is kept of its
// rows (see keptRows): the same sums to the bit.
func (m *Marker) columnsKept(s *rowScratch, y int, win [][]uint8) {
	k, w, r := s.kept, m.w, m.r
	n := len(k.tag)
	at := func(sy int) int { return max(0, min(m.h-1, sy)) }
	// The darkest and brightest channel: from the sums of the row before,
	// or of one a little before, less the rows that left the window (while
	// they are still held) and, below, plus those that came in.
	step := y - k.at
	carry := k.at >= 0 && step >= 1 && step <= r
	if carry {
		for sy := k.at - r; sy < y-r; sy++ {
			p := at(sy) % n
			if k.tag[p] != at(sy) {
				carry = false
				break
			}
			addBytes(k.clo, k.mn[p], true)
			addBytes(k.chi, k.mx[p], true)
		}
	}
	for i, row := range win {
		sy := at(y - r + i)
		p := sy % n
		if k.tag[p] != sy {
			k.tag[p] = sy
			lumaRow(k.l[p], k.mn[p], k.mx[p], row)
		}
		k.rows[i], k.place[i] = k.l[p], p
	}
	if carry {
		for sy := k.at + r + 1; sy <= y+r; sy++ {
			p := at(sy) % n
			addBytes(k.clo, k.mn[p], false)
			addBytes(k.chi, k.mx[p], false)
		}
	} else {
		clear(k.clo)
		clear(k.chi)
		for _, p := range k.place {
			addBytes(k.clo, k.mn[p], false)
			addBytes(k.chi, k.mx[p], false)
		}
	}
	k.at = y
	// Luma and its square, a row of the window after another as columns
	// sums them, four columns at a time.
	x := 0
	if n := w &^ 7; useSIMD && n > 0 {
		s.rowPtr = s.rowPtr[:0]
		for _, l := range k.rows {
			s.rowPtr = append(s.rowPtr, unsafe.SliceData(l))
		}
		squaresSIMD(&s.sum[0], &s.sum2[0], &s.rowPtr[0], len(s.rowPtr), n)
		x = n
	}
	for ; x+4 <= w; x += 4 {
		var a0, a1, a2, a3, b0, b1, b2, b3 float64
		for _, l := range k.rows {
			v := l[x : x+4 : x+4]
			a0 += v[0]
			b0 += float64(v[0] * v[0])
			a1 += v[1]
			b1 += float64(v[1] * v[1])
			a2 += v[2]
			b2 += float64(v[2] * v[2])
			a3 += v[3]
			b3 += float64(v[3] * v[3])
		}
		s.sum[x], s.sum[x+1], s.sum[x+2], s.sum[x+3] = a0, a1, a2, a3
		s.sum2[x], s.sum2[x+1], s.sum2[x+2], s.sum2[x+3] = b0, b1, b2, b3
	}
	for ; x < w; x++ {
		var a, b float64
		for _, l := range k.rows {
			a += l[x]
			b += float64(l[x] * l[x])
		}
		s.sum[x], s.sum2[x] = a, b
	}
	for x := range w {
		s.lo[x], s.hi[x] = float64(k.clo[x]), float64(k.chi[x])
	}
}

// markLen is how many pixels are marked at a time.
const markLen = 128

// markRun is what a run of pixels is marked by: the window's sums around
// each, the pixels in the window, the amplitudes, and the row's place
// between two rows of chips (gy = 1 - fy).
type markRun struct {
	sum, sum2, lo, hi [markLen]float64
	n, busy, flat     float64
	fy, gy            float64
}

// across is the field of the rows of chips c and c+1 at every column,
// bilinear between the chips' centres (s's until the next row of chips).
func (m *Marker) across(s *rowScratch, c int) (fa, fb []float64) {
	if s.fields[0] == nil {
		s.fields[0], s.fields[1] = make([]float64, m.w), make([]float64, m.w)
		s.chips = [2]int{-1, -1}
	}
	if s.chips[1] == c {
		s.chips[0], s.chips[1] = s.chips[1], s.chips[0]
		s.fields[0], s.fields[1] = s.fields[1], s.fields[0]
	}
	for i, c := range [2]int{c, mod(c+1, N)} {
		if s.chips[i] == c {
			continue
		}
		s.chips[i] = c
		t, f := (*[N]float64)(m.tile[c*N:]), s.fields[i]
		for x, fx := range m.cfx {
			x0 := uint(m.cx0[x]) % N
			f[x] = float64(t[x0]*(1-fx)) + float64(t[(x0+1)%N]*fx)
		}
	}
	return s.fields[0], s.fields[1]
}

func (m *Marker) row(s *rowScratch, y int, win [][]uint8, dst []uint8) {
	w, r := m.w, m.r
	if s.kept != nil && len(win) == 2*r+1 {
		m.columnsKept(s, y, win)
	} else {
		m.columns(s, win)
	}
	// The field's row: the chips above and below the row's centre.
	c := (float64(y)+0.5)/m.chip - 0.5
	f := math.Floor(c)
	fa, fb := m.across(s, mod(int(f), N))
	a := &s.run
	a.n, a.busy, a.flat = float64(len(win)*(2*r+1)), m.busy, m.flat
	a.fy = c - f
	a.gy = 1 - a.fy
	// Across: a running sum over the window's columns, edges repeated.
	var sum, sum2, lo, hi float64
	for i := -r; i <= r; i++ {
		x := max(0, min(i, w-1))
		sum, sum2, lo, hi = sum+s.sum[x], sum2+s.sum2[x], lo+s.lo[x], hi+s.hi[x]
	}
	src := win[len(win)/2]
	for x0 := 0; x0 < w; x0 += markLen {
		n := min(markLen, w-x0)
		from := 0
		if x0-r >= 0 && x0+n+r < w {
			// Away from the edges.
			i, o := x0+r+1, x0-r
			sI, sO := s.sum[i:i+n:i+n], s.sum[o:o+n:o+n]
			qI, qO := s.sum2[i:i+n:i+n], s.sum2[o:o+n:o+n]
			lI, lO := s.lo[i:i+n:i+n], s.lo[o:o+n:o+n]
			hI, hO := s.hi[i:i+n:i+n], s.hi[o:o+n:o+n]
			for k := range n {
				a.sum[k], a.sum2[k], a.lo[k], a.hi[k] = sum, sum2, lo, hi
				sum += sI[k] - sO[k]
				sum2 += qI[k] - qO[k]
				lo += lI[k] - lO[k]
				hi += hI[k] - hO[k]
			}
			from = n
		}
		for k := from; k < n; k++ {
			a.sum[k], a.sum2[k], a.lo[k], a.hi[k] = sum, sum2, lo, hi
			// Slide the window one column right.
			x := x0 + k
			xo, xi := max(0, x-r), min(w-1, x+r+1)
			sum += s.sum[xi] - s.sum[xo]
			sum2 += s.sum2[xi] - s.sum2[xo]
			lo += s.lo[xi] - s.lo[xo]
			hi += s.hi[xi] - s.hi[xo]
		}
		a.mark(dst[4*x0:4*(x0+n)], src[4*x0:4*(x0+n)], fa[x0:x0+n], fb[x0:x0+n])
	}
}

// mark marks the run's pixels src into dst; fa and fb are the field of the
// rows of chips above and below.
func (a *markRun) mark(dst, src []uint8, fa, fb []float64) {
	from := 0
	if n := len(fa) &^ 3; useSIMD && n > 0 {
		markSIMD(&dst[0], &src[0], a, &fa[0], &fb[0], n)
		from = n
	}
	n := a.n
	for x := from; x < len(fa); x++ {
		mean := a.sum[x] / n
		v := max(0, a.sum2[x]/n-float64(mean*mean))
		nvf := 1 / (1 + float64(nvfTheta*v))
		amp := float64(a.busy*(1-nvf)) + float64(a.flat*nvf)
		// Near white or black the mark cannot go both ways: the place is
		// moved away from the end by what it needs, at most amp; where the
		// picture has texture (a sky's clouds), by about half of that (see
		// shiftTexture).
		mlo, mhi := a.lo[x]/n, a.hi[x]/n
		share := 0.5 + 0.5/(1+float64(v/shiftTexture))
		shift := float64(share * (max(0, amp-mlo) - max(0, amp-(255-mhi))))
		room := min(mlo+shift, 255-(mhi+shift))
		amp = min(amp, max(room, 0)+0.3)
		d := shift + float64(amp*(float64(fa[x]*a.gy)+float64(fb[x]*a.fy)))
		p, out := src[4*x:4*x+4:4*x+4], dst[4*x:4*x+4:4*x+4]
		for ch := range 3 {
			out[ch] = uint8(max(0, min(255, math.Round(float64(p[ch])+d))))
		}
		out[3] = p[3]
	}
}
