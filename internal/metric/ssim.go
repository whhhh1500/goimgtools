// Package metric measures how alike two pictures are.
package metric

import (
	"encoding/binary"
	"fmt"
	"image"
	"sync/atomic"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// ssimTaps is the side of SSIM's window.
const ssimTaps = 11

// ssimWindow is the 11-tap Gaussian (sigma 1.5) of SSIM, normalized: the
// window of Wang, Bovik, Sheikh and Simoncelli's reference, as constants
// so that the score is the same on every processor.
var ssimWindow = [ssimTaps]float64{
	0.00102838008447911, 0.007598758135239185, 0.03600077212843083, 0.10936068950970002, 0.2130055377112537,
	0.26601172486179436,
	0.2130055377112537, 0.10936068950970002, 0.03600077212843083, 0.007598758135239185, 0.00102838008447911,
}

// ssimTile is how many places across are filtered together: the window's 11
// rows of five quantities for that many (225KB) stay in the processor's
// second cache from row to row, which those of a wide picture do not.
const ssimTile = 512

// SSIM is the structural similarity of sb to sa (see inspect.SSIM), which
// must be the same size. It reads both to their ends; it closes neither.
//
// The rows are taken a few at a time and cut across into tiles. With helpers
// (pipeline.Env.SetHelpers) the tiles are shared out and the next rows are
// read, both pictures at once, while these are measured. The score is the
// same number either way: the ratios are added in the order of the pixels.
func SSIM(sa, sb pipeline.Source) (float64, error) {
	ba, bb := sa.Bounds(), sb.Bounds()
	if ba.Size() != bb.Size() {
		return 0, fmt.Errorf("goimgtools: SSIM of images of different sizes, %v and %v", ba.Size(), bb.Size())
	}
	w, h := ba.Dx(), ba.Dy()
	// The window, or the whole picture when it is smaller.
	kw, kh := min(ssimTaps, w), min(ssimTaps, h)
	n := w - kw + 1 // the places a window fits across
	s := &ssimSums{w: w, n: n, kw: kw, kh: kh, wx: window(kw), wy: window(kh)}
	tiles := (n + ssimTile - 1) / ssimTile
	env := pipeline.EnvOf(sa)
	// The pixels of the batch's rows of both pictures (with helpers of the
	// next batch's too), the kh rows of a window filtered across, the
	// batch's ratios, and what each lane works in.
	const lane = 5*(ssimTile+ssimTaps-1) + 5*ssimTile
	batch, sets, lanes := 4, 1, 1
	bytes := func() int64 {
		return int64(sets)*2*int64(batch)*4*int64(w) + ((int64(kh)*5+int64(batch))*int64(n)+int64(lanes)*lane)*8
	}
	need := bytes()
	if p := min(env.Helpers()+1, tiles+2); p > 1 {
		batch, sets, lanes = 8, 2, p
		if more := bytes(); env.Budget.TryReserveWork(more) {
			need = more
		} else {
			batch, sets, lanes = 4, 1, 1
		}
	}
	if lanes == 1 {
		if err := env.Budget.Reserve(need, "ssim rows"); err != nil {
			return 0, err
		}
	}
	defer env.Budget.Release(need)
	s.ring = make([]float64, kh*5*n)
	ratios := make([]float64, batch*n)
	work := make([]float64, lanes*lane)
	// The strips as NRGBA: the stages that make them are closed (their
	// buffers given back to the budget), the sources under them are not.
	keep := func(*image.NRGBA) error { return nil }
	ma, mb := pipeline.Map(noClose{sa}, keep), pipeline.Map(noClose{sb}, keep)
	defer ma.Close()
	defer mb.Close()
	in := [2]*ssimInput{
		{r: pipeline.NewRowReader(ma), b: ba},
		{r: pipeline.NewRowReader(mb), b: bb},
	}
	for _, p := range in {
		for i := range sets {
			p.rows[i] = make([]uint8, batch*4*w)
		}
	}
	// failed is the error of the row that comes first, the first picture's
	// before the second's, whichever was read first.
	failed := func() error {
		a, b := in[0], in[1]
		switch {
		case a.err != nil && (b.err == nil || a.y <= b.y):
			return a.err
		case b.err != nil:
			return fmt.Errorf("second image: %w", b.err)
		}
		return nil
	}
	env.Parallel(lanes, func(int) {
		for i := s.jobs.Add(1) - 1; i < 2; i = s.jobs.Add(1) - 1 {
			in[i].read(0, min(batch, h), 0)
		}
	})
	var total float64
	for y0 := 0; y0 < h; y0 += batch {
		if err := failed(); err != nil {
			return 0, err
		}
		y1 := min(y0+batch, h)
		next := min(y1+batch, h)
		set := y0 / batch % sets
		pa, pb := in[0].rows[set], in[1].rows[set]
		if lanes == 1 {
			for t := range tiles {
				s.tile(t, y0, y1, pa, pb, ratios, work)
			}
		} else {
			s.jobs.Store(0)
			env.Parallel(lanes, func(k int) {
				for i := int(s.jobs.Add(1)) - 1; i < tiles+2; i = int(s.jobs.Add(1)) - 1 {
					if i < 2 {
						in[i].read(y1, next, 1-set)
					} else {
						s.tile(i-2, y0, y1, pa, pb, ratios, work[k*lane:][:lane])
					}
				}
			})
		}
		for y := max(y0, kh-1); y < y1; y++ {
			for _, v := range ratios[(y-y0)*n:][:n] {
				total += v
			}
		}
		if lanes == 1 {
			in[0].read(y1, next, 0)
			in[1].read(y1, next, 0)
		}
	}
	if err := in[0].r.Drain(); err != nil {
		return 0, err
	}
	if err := in[1].r.Drain(); err != nil {
		return 0, fmt.Errorf("second image: %w", err)
	}
	return total / float64(n*(h-kh+1)), nil
}

// ssimInput is one of the two pictures.
type ssimInput struct {
	r    *pipeline.RowReader
	b    image.Rectangle
	rows [2][]uint8 // the pixels of a batch of rows, NRGBA
	y    int        // the row err is of
	err  error
}

// read puts the rows y0 to y1 in set i.
func (p *ssimInput) read(y0, y1, i int) {
	n := 4 * p.b.Dx()
	for y := y0; y < y1; y++ {
		strip, err := p.r.Row(p.b.Min.Y + y)
		if err != nil {
			p.y, p.err = y, err
			return
		}
		m := strip.(*image.NRGBA)
		copy(p.rows[i][(y-y0)*n:][:n], m.Pix[m.PixOffset(p.b.Min.X, p.b.Min.Y+y):])
	}
}

// brightness puts that of the pixels of row (NRGBA) in out.
func brightness(out []float64, row []uint8) {
	x := 0
	if n := len(out) &^ 3; useSIMD && n > 0 && solid(row) {
		lumaSIMD(&out[0], &row[0], n)
		x = n
	}
	for ; x < len(out); x++ {
		q := row[4*x : 4*x+4 : 4*x+4]
		// Laid on white, then Rec. 601.
		a := float64(q[3]) / 255
		c := func(v uint8) float64 { return float64(float64(v)*a) + float64(255*(1-a)) }
		out[x] = float64(0.299*c(q[0])) + float64(0.587*c(q[1])) + float64(0.114*c(q[2]))
	}
}

// ssimSums makes the ratios of SSIM from the pixels of the pictures.
type ssimSums struct {
	w, n, kw, kh int
	wx, wy       []float64
	// ring holds the last kh rows of the five quantities (x, y, x², y²,
	// xy) filtered across, a tile after the other: row y's quantity i of a
	// tile n places wide is at ((y%kh)*5+i)*n in it.
	ring []float64
	jobs atomic.Int64
}

// tile takes the rows y0 to y1 of tile t, whose pixels are in pa and pb, and
// puts the ratios of the windows that end at them in ratios. The rows of a
// tile must come in order. work is 5*(ssimTile+ssimTaps-1)+5*ssimTile values
// to work in.
func (s *ssimSums) tile(t, y0, y1 int, pa, pb []uint8, ratios, work []float64) {
	x0 := t * ssimTile
	n := min(ssimTile, s.n-x0)
	w := n + s.kw - 1
	kh := s.kh
	ring := s.ring[x0*5*kh:][:n*5*kh]
	la, lb, aa, bb, ab := work[:w], work[w:2*w], work[2*w:3*w], work[3*w:4*w], work[4*w:5*w]
	down := work[5*w:][:5*n]
	var cols [ssimTaps][]float64
	col := cols[:kh]
	const c1, c2 = (0.01 * 255) * (0.01 * 255), (0.03 * 255) * (0.03 * 255)
	for y := y0; y < y1; y++ {
		brightness(la, pa[4*((y-y0)*s.w+x0):][:4*w])
		brightness(lb, pb[4*((y-y0)*s.w+x0):][:4*w])
		x := 0
		if n := w &^ 3; useSIMD && n > 0 {
			productsSIMD(&aa[0], &bb[0], &ab[0], &la[0], &lb[0], n)
			x = n
		}
		for ; x < w; x++ {
			p, q := la[x], lb[x]
			aa[x], bb[x], ab[x] = float64(p*p), float64(q*q), float64(p*q)
		}
		// Across: the window's weighted sums of the five quantities.
		r := ring[(y%kh)*5*n:][:5*n]
		for i, q := range [5][]float64{la, lb, aa, bb, ab} {
			across(r[i*n:][:n], q, s.wx)
		}
		if y+1 < kh {
			continue
		}
		// Down: the kh rows ending here, the oldest first.
		for i := range 5 {
			for k := range col {
				col[k] = ring[(((y+1-kh+k)%kh)*5+i)*n:][:n]
			}
			downward(down[i*n:][:n], col, s.wy)
		}
		out := ratios[(y-y0)*s.n+x0:][:n]
		ma, mb, sa2, sb2, sab := down[:n], down[n:2*n], down[2*n:3*n], down[3*n:4*n], down[4*n:]
		x = 0
		if m := n &^ 3; useSIMD && m > 0 {
			ratiosSIMD(&out[0], &down[0], n, m, &[2]float64{c1, c2})
			x = m
		}
		for ; x < n; x++ {
			mx, my := ma[x], mb[x]
			vx := sa2[x] - float64(mx*mx)
			vy := sb2[x] - float64(my*my)
			cxy := sab[x] - float64(mx*my)
			num := float64(float64(2*mx*my)+c1) * float64(float64(2*cxy)+c2)
			den := float64(float64(mx*mx)+float64(my*my)+c1) * float64(vx+vy+c2)
			out[x] = num / den
		}
	}
}

// solid reports whether every pixel of row (NRGBA) is opaque.
func solid(row []uint8) bool {
	a := uint32(0xff000000)
	for ; len(row) >= 4; row = row[4:] {
		a &= binary.LittleEndian.Uint32(row)
	}
	return a == 0xff000000
}

// noClose keeps the caller's source open when a stage over it is closed.
type noClose struct{ pipeline.Source }

func (noClose) Close() error { return nil }

// across puts in dst the weighted sums of src under the window wt at each
// place it fits (len(src)-len(wt)+1 of them), each summed from the first
// tap on. The values are never negative, so that a sum may start from its
// first term.
func across(dst, src, wt []float64) {
	if len(wt) != ssimTaps {
		for x := range dst {
			var a float64
			for k, t := range wt {
				a += float64(t * src[x+k])
			}
			dst[x] = a
		}
		return
	}
	t := (*[ssimTaps]float64)(wt)
	if n := len(dst) &^ 3; useSIMD && n > 0 && len(src) >= len(dst)+ssimTaps-1 {
		acrossSIMD(&dst[0], &src[0], &t[0], n)
		dst, src = dst[n:], src[n:]
	}
	for x := range dst {
		s := src[x : x+ssimTaps : x+ssimTaps]
		a := float64(t[0] * s[0])
		a += float64(t[1] * s[1])
		a += float64(t[2] * s[2])
		a += float64(t[3] * s[3])
		a += float64(t[4] * s[4])
		a += float64(t[5] * s[5])
		a += float64(t[6] * s[6])
		a += float64(t[7] * s[7])
		a += float64(t[8] * s[8])
		a += float64(t[9] * s[9])
		a += float64(t[10] * s[10])
		dst[x] = a
	}
}

// downward puts in dst the weighted sums of the rows (each as long as dst)
// under the window wt, a tap to a row, summed from the first row on.
func downward(dst []float64, rows [][]float64, wt []float64) {
	n := len(dst)
	if len(wt) != ssimTaps {
		clear(dst)
		for k, t := range wt {
			for x, v := range rows[k][:n] {
				dst[x] += float64(t * v)
			}
		}
		return
	}
	t := (*[ssimTaps]float64)(wt)
	r0, r1, r2, r3, r4, r5 := rows[0][:n], rows[1][:n], rows[2][:n], rows[3][:n], rows[4][:n], rows[5][:n]
	r6, r7, r8, r9, r10 := rows[6][:n], rows[7][:n], rows[8][:n], rows[9][:n], rows[10][:n]
	x := 0
	if useSIMD && n >= 4 {
		p := [ssimTaps]*float64{&r0[0], &r1[0], &r2[0], &r3[0], &r4[0], &r5[0], &r6[0], &r7[0], &r8[0], &r9[0], &r10[0]}
		x = n &^ 3
		downwardSIMD(&dst[0], &p[0], &t[0], x)
	}
	for ; x < n; x++ {
		a := float64(t[0] * r0[x])
		a += float64(t[1] * r1[x])
		a += float64(t[2] * r2[x])
		a += float64(t[3] * r3[x])
		a += float64(t[4] * r4[x])
		a += float64(t[5] * r5[x])
		a += float64(t[6] * r6[x])
		a += float64(t[7] * r7[x])
		a += float64(t[8] * r8[x])
		a += float64(t[9] * r9[x])
		a += float64(t[10] * r10[x])
		dst[x] = a
	}
}

// window is the Gaussian window of n taps (11, or fewer for a smaller
// picture: its middle, normalized again).
func window(n int) []float64 {
	if n == ssimTaps {
		return ssimWindow[:]
	}
	off := (ssimTaps - n) / 2
	w := append([]float64(nil), ssimWindow[off:off+n]...)
	var s float64
	for _, v := range w {
		s += v
	}
	for i := range w {
		w[i] /= s
	}
	return w
}
