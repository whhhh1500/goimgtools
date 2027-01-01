package watermark

import (
	"math"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"
)

// WorkingSide is the most pixels along the shorter side, and twice that
// along the longer, of the picture Detect is given: a larger one is to be
// reduced first (by averaging), which keeps the mark.
const WorkingSide = 1024

const (
	sub = 2       // samples of a folded tile per chip, each way
	ns  = sub * N // samples of a folded tile along a side
)

// Parallel runs fn(0), fn(1), …, fn(n-1), each once, at the same time as
// far as it can, and returns when all have returned (pipeline.Env's
// Parallel). Detect's result is the same with any.
type Parallel func(n int, fn func(i int))

// Detect looks for a mark made with the key in the luminance of a picture
// (w x h values, 0 to 255, rows top to bottom) and returns its payload.
// par, if not nil, shares the work out; the result does not depend on it.
func Detect(lum []float64, w, h int, k Key, par Parallel) ([]byte, bool) {
	// The search works on single precision (see DetectInPlace): a copy.
	l := make([]float32, len(lum))
	for i, v := range lum {
		l[i] = float32(v)
	}
	return detect(l, w, h, k, par, true, nil, nil)
}

// DetectInPlace is Detect using lum for its own work: what lum holds
// afterwards is not the picture. It needs a picture's worth of memory less;
// with spare (w x h values at least, or nil) one more. stop (nil: never) is
// asked between the steps of the search, from more than one goroutine: once
// it is true the search ends without a mark.
//
// The brightness, and the whitened picture made of it, are kept in single
// precision: each block of the whitening, and the spectrum the tiling is
// looked for in, are worked out in it anyway, so a picture's values were
// rounded to it on their way in; kept so, the picture takes half the
// memory all along.
func DetectInPlace(lum, spare []float32, w, h int, k Key, par Parallel, stop func() bool) ([]byte, bool) {
	return detect(lum, w, h, k, par, true, spare, stop)
}

// ChromaStore is storage for the colour CleanChroma reads (cb and cr, n
// values each), of which DetectInPlace can then be given spare (cb's).
func ChromaStore(n int) (spare, cb, cr []float32) {
	cb, cr = make([]float32, n), make([]float32, n)
	return cb, cb, cr
}

func detect(lum []float32, w, h int, k Key, par Parallel, own bool, spare []float32, stop func() bool) ([]byte, bool) {
	if w < 32 || h < 32 {
		return nil, false
	}
	if stop == nil {
		stop = func() bool { return false }
	}
	p := newPatterns(k)
	// The detectors keep par as it is: nil, they work alone and share their
	// scratch.
	d := &detector{k: k, p: p, w: w, h: h, par: par, pool: new(scratchPool)}
	par = d.parallel
	// The whole picture's residual first: the windows below take theirs
	// from it.
	d.residualOf(lum, own, spare)
	lum = nil
	// What the passes left (the first pass, a picture's worth) is collected
	// now, while little is in use, and the memory given back, rather than the
	// heap left to grow to twice what is in use and the next stages to ask
	// for more where what they need does not fit in what was freed; the same
	// before the corners and before the second reading
	// (inspect.ReadWatermark). (The peak of reading, the program included, a
	// test picture of 3000 x 2000 without a mark, one of 6000 x 4000 without,
	// one turned by 30° and cropped, which reads nothing, and one with a mark:
	// 57.4, 50.9, 49.9 and 57.8MB, against 91.0, 85.0, 83.6 and 63.3MB
	// without the three, and 68.4, 55.3, 54.3 and 57.9MB collecting without
	// giving back; 2% to 5% longer where nothing is found.)
	debug.FreeOSMemory()
	// The tiling is looked for in the whole picture and in its middle,
	// half as wide and high: in a photograph, perspective changes the
	// tile's size and angle across the picture, which spreads the
	// reference's peaks over the whole and much less over the middle.
	type found struct {
		c  candidate
		in *detector
	}
	// within searches the windows of half the width and height at these
	// places, each in a detector of its own, and returns the best of what
	// they find, by the spectrum's score.
	cw, ch := w/2, h/2
	within := func(at [][2]int, n int) []found {
		searched := make([][]found, len(at))
		if cw >= 128 && ch >= 128 {
			par(len(at), func(i int) {
				if stop() {
					return
				}
				dw := &detector{k: k, p: p, w: cw, h: ch, par: d.par}
				dw.prepareOf(d.r[at[i][1]*w+at[i][0]:], w)
				for _, c := range dw.search() {
					searched[i] = append(searched[i], found{c, dw})
				}
				// Only its spectrum is wanted from here on (polish, lsq).
				dw.searched()
			})
		}
		var all []found
		for _, s := range searched {
			all = append(all, s...)
		}
		byZ(all, func(f found) float64 { return f.c.z })
		return all[:min(n, len(all))]
	}
	var whole, middle []found
	par(2, func(i int) {
		if i == 0 {
			d.prepareOf(d.r, w)
			for _, c := range d.search() {
				whole = append(whole, found{c, d})
			}
			// As for the windows: only the spectrum is wanted from here on.
			d.searched()
			return
		}
		middle = within([][2]int{{w / 4, h / 4}}, 4)
	})
	cands := append(whole, middle...)
	byZ(cands, func(f found) float64 { return f.c.z })
	// What the candidates share is worked out before they are shared out.
	d.classOf()
	d.syncFFT(0)
	d.syncFFT(1)
	// The quick way for every candidate: the tiling from the spectrum,
	// placed by the sync pattern, its halves and regions. The first by
	// rank whose payload checks is the answer: candidates are taken in
	// order, and none is begun after a better-ranked one has been read.
	type placed struct {
		B       mat2
		m       mapping
		z       float64
		ok      bool // placed well enough to try (z of 4.5 or more)
		payload []byte
		read    bool
	}
	var tried []placed
	// quickly places cands (those ranked from on, quickly: see quickFrom)
	// and reads them.
	quickly := func(cands []found, from int) ([]byte, bool) {
		out := make([]placed, len(cands))
		// The tilings from the spectra first, for all of them (a few
		// milliseconds), and then the spectra go: placing and reading take
		// memory of their own.
		tilings := make([]mat2, len(cands))
		par(len(cands), func(rank int) {
			f := cands[rank]
			B := f.in.polish(f.c)
			if b2, ok := f.in.lsq(B); ok {
				B = b2
			}
			tilings[rank] = B
		})
		for _, f := range cands {
			f.in.mag, f.in.magBox = nil, nil
		}
		debug.FreeOSMemory() // see above, after the residual
		var first atomic.Int64
		first.Store(int64(len(cands)))
		par(len(cands), func(rank int) {
			if int64(rank) > first.Load() || stop() {
				return
			}
			B := tilings[rank]
			dd := d.worker()
			defer d.done(dd)
			dd.quick = rank >= from
			det := float64(B[0][0]*B[1][1]) - float64(B[0][1]*B[1][0])
			if !(math.Abs(det) > 1e-12) {
				return
			}
			// The tile's sides in pixels: the columns of the inverse of B's
			// transpose.
			uy, ux := B[1][1]/det, -B[1][0]/det
			vy, vx := -B[0][1]/det, B[0][0]/det
			if math.Hypot(uy, ux) > 2*float64(max(w, h)) || math.Hypot(vy, vx) > 2*float64(max(w, h)) {
				return
			}
			m, z := dd.align(B)
			if z < 4.5 {
				return
			}
			o := placed{B: B, m: m, z: z, ok: true}
			o.payload, o.read = dd.decode(m)
			out[rank] = o
			if o.read {
				for cur := first.Load(); int64(rank) < cur && !first.CompareAndSwap(cur, int64(rank)); cur = first.Load() {
				}
			}
		})
		for _, o := range out {
			if o.read {
				return o.payload, true
			}
			if o.ok {
				tried = append(tried, o)
			}
		}
		return nil, false
	}
	if payload, ok := quickly(cands, quickFrom); ok {
		return payload, true
	}
	// The slower ways for the two tilings the sync pattern liked best,
	// where it was found at all (a wrong tiling scores about 4): the
	// whole mapping adjusted for the sync pattern, and a photograph's
	// perspective from the tile's size around the middle; in that order.
	slices.SortStableFunc(tried, func(a, b placed) int {
		if a.z > b.z {
			return -1
		}
		if a.z < b.z {
			return 1
		}
		return 0
	})
	var best []placed
	for _, t := range tried[:min(2, len(tried))] {
		if t.z < 6 {
			break
		}
		best = append(best, t)
	}
	type result struct {
		payload []byte
		read    bool
	}
	slow := make([]result, 2*len(best))
	par(len(slow), func(j int) {
		if stop() {
			return
		}
		t, dd := best[j/2], d.worker()
		defer d.done(dd)
		if j%2 == 0 {
			// Read whatever its score: adjusted to a fraction of a pixel, the
			// payload stands out more even where the sync pattern hardly
			// does (0.3 to 1 dB on the Kodak photographs turned, resized or
			// untouched). (Measured with 3 keys on the 24 Kodak photographs at
			// Strength 0.75 after 18 attacks: 1188 readings of 1296 against
			// 1184 when read only with the sync pattern 0.5 higher.)
			m2, _ := dd.optimize(t.m)
			slow[j].payload, slow[j].read = dd.decode(m2)
		} else if mp, ok := dd.perspective(t.B); ok {
			if m3, z3 := dd.optimize(dd.orient(mp)); z3 >= 4.5 {
				slow[j].payload, slow[j].read = dd.decode(m3)
			}
		}
	})
	for _, r := range slow {
		if r.read {
			return r.payload, true
		}
	}
	// Last, in the four corners, half as wide and high, for a mark that
	// is left in only part of the picture (a screenshot whose flat parts
	// were compressed away, the sharper part of a photograph): the best four
	// tilings found there, placed quickly. (Measured with the 22 attacks on 5
	// pictures with 3 keys: 276 marks of 330 read against 271, the screen
	// mark 293 against 288, most of them photographs of a screen. More of the
	// corners' tilings, or the best placed region by region too, read no more
	// and took longer where nothing is found; searched with the rest at first,
	// the corners took a marked picture 76% longer to read.)
	// The whole picture's spectrum is not wanted from here on: the corners
	// have their own, and what follows them reads only the residual.
	d.mag, d.magBox, d.magMax = nil, nil, nil
	debug.FreeOSMemory() // see above, after the residual
	corners := [][2]int{{0, 0}, {w - cw, 0}, {0, h - ch}, {w - cw, h - ch}}
	if payload, ok := quickly(within(corners, 4), 0); ok {
		return payload, true
	}
	// Last, in a picture of fewer than three tiles along its shorter side,
	// where the spectrum hardly shows the tiling, the tilings a crop of a
	// small picture keeps: the tile of each smallest chip (see
	// nativePeriods), not turned. (Measured with 3 keys on the 24 Kodak
	// photographs marked at Strength 0.75 and cropped to 40% and 25% of
	// each side: 115 of 144 against 104; crops of 136 x 100 and 128 x 96,
	// under a tile, of 4 pictures of 512 x 384 at Strength 0.75 and 1, as
	// they are and after JPEG 90, 48 of 48 against 22. With other keys,
	// none of 864 attacked photographs; reading the 24 photographs
	// unmarked took 2% longer.)
	var native []float64
	for _, p := range nativePeriods {
		if float64(min(w, h)) < 3*p {
			native = append(native, p)
		}
	}
	got := make([][]byte, len(native))
	par(len(native), func(j int) {
		if stop() {
			return
		}
		dd, p := d.worker(), native[j]
		defer d.done(dd)
		m, z := dd.align(mat2{{1 / p, 0}, {0, 1 / p}})
		if z < 4.5 {
			return
		}
		payload, ok := dd.decode(m)
		if !ok {
			m2, _ := dd.optimize(m)
			payload, ok = dd.decode(m2)
		}
		if ok {
			got[j] = payload
		}
	})
	for _, payload := range got {
		if payload != nil {
			return payload, true
		}
	}
	return nil, false
}

// nativePeriods are the tile's sides, in pixels, with the smallest chips
// a mark is made with: of a pixel (Blind on a small busy picture, see
// smallSide), and each kind's minChip.
var nativePeriods = [...]float64{N, N * kinds[Blind].minChip, N * kinds[Screen].minChip}

// byZ sorts v by score, best first, ties kept in order.
func byZ[T any](v []T, z func(T) float64) {
	slices.SortStableFunc(v, func(a, b T) int {
		za, zb := z(a), z(b)
		if za > zb {
			return -1
		}
		if za < zb {
			return 1
		}
		return 0
	})
}

type detector struct {
	k      Key
	p      *patterns
	w, h   int
	r      []float32 // the picture, whitened and evened out
	hp, wp int       // the size of its spectrum (powers of two)
	mag    []float32 // its spectrum's magnitude over its median (a half map, as the next two: see halfRow)
	magMax []float32 // the largest of mag over 3 x 3 bins
	magBox []float32 // the mean of mag over 3 x 3 bins
	syncFT [2][]complex64
	// quick: align leaves out the regions when the whole picture
	// scores low.
	quick bool
	// Scratch of fold and corr, which are called a few thousand times.
	foldAcc  []float64
	foldSum  [][2]float64
	corrBuf  []complex64
	corrOut  [2][]float64
	corrNext int
	// Memory for spectrum, when it is given some.
	specBuf []complex64
	// The columns of fft2 (see fft2With).
	fftCol []complex64
	// Scratch of decode: foldWeighed's sums and the trellis.
	wSum  [][2]float64
	trel  *trellis[float64]
	class []uint8  // see classOf
	par   Parallel // nil: one thing at a time
	// The scratch the workers of one reading take turns with (see worker).
	pool *scratchPool
}

// scratch is a worker's scratch: the detector's fields of that name.
type scratch struct {
	foldAcc  []float64
	foldSum  [][2]float64
	corrBuf  []complex64
	corrOut  [2][]float64
	corrNext int
	fftCol   []complex64
	wSum     [][2]float64
	trel     *trellis[float64]
}

// scratchPool holds the scratch no worker is using (nil: none is kept).
type scratchPool struct {
	mu   sync.Mutex
	free []scratch
}

func (p *scratchPool) get() scratch {
	if p == nil {
		return scratch{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := len(p.free); n > 0 {
		s := p.free[n-1]
		p.free = p.free[:n-1]
		return s
	}
	return scratch{}
}

func (p *scratchPool) put(s scratch) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.free = append(p.free, s)
	p.mu.Unlock()
}

// parallel runs fn(0) to fn(n-1) with d's Parallel, or one after another.
func (d *detector) parallel(n int, fn func(i int)) {
	if d.par == nil {
		for i := range n {
			fn(i)
		}
		return
	}
	d.par(n, fn)
}

// worker is d for one goroutine: what d has worked out is shared, read
// only, and the scratch is its own, taken from d's pool: give it back with
// done. Without a Parallel it is d.
func (d *detector) worker() *detector {
	if d.par == nil {
		return d
	}
	c := *d
	s := d.pool.get()
	c.foldAcc, c.foldSum, c.corrBuf, c.corrOut, c.corrNext = s.foldAcc, s.foldSum, s.corrBuf, s.corrOut, s.corrNext
	c.fftCol, c.wSum, c.trel = s.fftCol, s.wSum, s.trel
	return &c
}

// done gives the scratch of w, from worker, back to the pool.
func (d *detector) done(w *detector) {
	if w == d {
		return
	}
	d.pool.put(scratch{w.foldAcc, w.foldSum, w.corrBuf, w.corrOut, w.corrNext, w.fftCol, w.wSum, w.trel})
}

// evenRadius is the radius of the window evenOut evens the picture out
// over, evenFloor the share of the median of its local sizes added to each
// one, and whitenRadius the radius of the bins spectrum divides the
// spectrum by. A small window with little of a floor lets the flat parts
// of a damaged copy count fully, and a smoother spectrum keeps the
// reference's peaks standing out. (Measured with the picture whitened as a
// whole, with the 22 attacks on 5 pictures with 3 keys, against 8, 1 and
// 3: 271 marks of 330 read against 244, with 3 other keys 271 against 243,
// the screen mark 288 against 279. Floors of 0.125 and 0.5: 273 and 264;
// with whitenRadius 3, windows of 2, 4, 8 and 16: 264, 263, 259 and 239;
// with a window of 4, whitenRadius 5, 10 and 15: 271, 257 and 240. On the
// 24 Kodak photographs, not used to choose them, after 18 attacks: 400
// readings of 432 against 393, crops to 40% 18 against 14; the blind mark
// at Strength 0.6 320 against 289. Whitened block by block, windows of 2
// to 8 and floors of 0.125 to 0.5 kept the payload's SNR within 0.2 dB.)
const (
	evenRadius   = 3
	evenFloor    = 0.25
	whitenRadius = 7
)

// prepareOf works out the spectrum the tiling is looked for in: that of
// the residual (see residual), whitened; r is d.h rows of d.w values,
// stride apart. The search's map (magMax) and then what follows it
// (magBox, see searched) share the transform's memory with the spectrum.
func (d *detector) prepareOf(r []float32, stride int) {
	mag, rest := d.spectrum(r, stride)
	if m := float32(medianHalf(mag, d.wp, d.hp, rest)); m > 0 {
		for i := range mag {
			mag[i] /= m
		}
	}
	d.mag = mag
	d.magMax = maxHalf(rest, mag, d.wp, d.hp)
}

// searched is for when the search is done: magMax gives way to magBox.
func (d *detector) searched() {
	d.magBox = boxHalf(d.magMax, d.mag, d.wp, d.hp, 1)
	d.magMax = nil
}

// residual works out what the tiles are folded from (r), and the spectrum
// is taken of: the picture whitened block by block (localWhiten), evened
// out, and whitened block by block again. A photograph's texture runs
// different ways in different places, which a block's own spectrum takes
// out and the whole picture's does not; a photograph of a screen's moiré,
// strong at a few frequencies, it takes down to the rest. (Measured with
// 3 keys on the 24 Kodak photographs marked at Strength 0.75, after the 18
// attacks made with Pillow: 1246 readings of 1296 against 1217 with the
// picture whitened as a whole, cropped to 25% 42 against 30, to 40% 62
// against 51, WebP 60 72 against 67, made 70% and JPEG 80 72 against 71;
// on 5 other pictures, among them a screenshot and a photograph mostly of
// a smooth background, after 13 attacks, 159 against 154, none fewer. With
// the mapping found, blocks of 16, 64 and 128 kept less of the payload, as
// did the picture whitened as a whole first. The spectrum of the picture
// whitened as a whole, with the tiles folded from this, read 1239 and 155.)
func (d *detector) residual(lum []float32) { d.residualOf(lum, false, nil) }

// residualOf is residual; with own, lum is d's to use and the second pass
// is written over it (it is not read again); the first pass goes into spare
// when that is not nil.
func (d *detector) residualOf(lum []float32, own bool, spare []float32) {
	r := d.localWhitenInto(lum, localFloorFirst, spare)
	// lum, when it is d's, is free between the passes: evenOut's scratch.
	var into, loc []float32
	if own {
		into, loc = lum, lum
	}
	d.evenOutWith(r, loc)
	d.r = d.localWhitenInto(r, localFloorSecond, into)
	// The classes of the places (wanted by every reading) now, with the
	// first pass's memory, done with, for their energy.
	d.classOfWith(r)
}

// evenOut divides each place by the size of the picture around it, so
// that flat areas, where the whitened picture is mostly the mark, count as
// much as busy ones.
func (d *detector) evenOut(r []float32) { d.evenOutWith(r, nil) }

// evenOutWith is evenOut with scratch (as long as r at least, and not r),
// or its own when that is nil.
func (d *detector) evenOutWith(r []float32, scratch []float32) {
	loc := scratch
	if loc == nil {
		loc = make([]float32, len(r))
	}
	loc = loc[:len(r)]
	for i, v := range r {
		loc[i] = float32(float64(v) * float64(v))
	}
	boxClampInPlace(loc, d.w, d.h, evenRadius)
	for i, v := range loc {
		loc[i] = float32(math.Sqrt(float64(v)))
	}
	med := median(loc)
	for i := range r {
		// Nothing to even out where the picture is flat all round.
		if s := float64(loc[i]) + float64(evenFloor*med); s > 0 {
			r[i] = float32(float64(r[i]) / s)
		} else {
			r[i] = 0
		}
	}
}

// localBlock is the side of the blocks localWhiten works on (a power of
// two), and localFloorFirst and localFloorSecond its floor in residual's
// first pass and second. Without a floor a flat part's little noise, all
// that JPEG 30 leaves of a smooth background, is made as loud as the rest;
// too much of one, and the blocks are whitened alike. (Measured as in
// residual, with the spectrum of the picture whitened as a whole: floors
// of 0, 0.25, 2, 4 and 8 in both passes read 156, 157, 154, 153 and 154 of
// the 5 pictures and 1236, 1239, 1240, 1237 and 1231 of the Kodak
// photographs, all with fewer after JPEG 30 or WebP 60 than the picture
// whitened as a whole; 0.5 and 4, 1 and 8, 2 and 4 and 0.5 and 8 156,
// 155, 154 and 154 and 1239 to 1240, none fewer. With the spectrum of
// this, 0.25 and 1 read 165 and 1254, but one fewer after JPEG 30 and
// after WebP 60; 0.5 and 2 163 and 1250, the same.)
const (
	localBlock       = 32
	localFloorFirst  = 1.0
	localFloorSecond = 4.0
)

// localWhiten returns y whitened block by block: blocks of localBlock,
// overlapping by half, each windowed by a sine on the way in and again on
// the way out (the products sum to one), its mean taken out and its
// spectrum divided by its own mean magnitude over 3 x 3 bins plus floor
// times that mean over the blocks (Welch's method, over every other row of
// them); the picture mirrored past its edges. Two blocks side by side go
// through one complex transform, as its real and imaginary parts. Rows of
// blocks two apart do not overlap: the even ones, then the odd ones, are
// added in, so the sum is the same however the work is shared out.
//
// A place's value is kept in single precision, as the blocks are: each
// block's part is added to it in double precision and the sum rounded.
func (d *detector) localWhiten(y []float32, floor float64) []float32 {
	return d.localWhitenInto(y, floor, nil)
}

// localWhitenInto is localWhiten written to into (cleared first; not y)
// when that is not nil.
func (d *detector) localWhitenInto(y []float32, floor float64, into []float32) []float32 {
	w, h := d.w, d.h
	const hop, n = localBlock / 2, localBlock * localBlock
	rows, cols := (h+hop-1)/hop+1, (w+hop-1)/hop+1
	f := &blocks{y: y, w: w, h: h, cols: cols, plan: planOf(localBlock)}
	for i := range f.win {
		f.win[i] = math.Sin(float64(math.Pi*(float64(i)+0.5)) / localBlock)
	}
	// The mean of the smoothed magnitudes, over the even rows of blocks
	// (Welch's method), summed row by row and then in order.
	var base block
	if floor > 0 {
		half := (rows + 1) / 2
		sums := make([][n]float64, half)
		counts := make([]int, half)
		d.parallel(half, func(k int) {
			s := newWhitener()
			for c := 0; c < cols; c += 2 {
				s.load(f, 2*k*hop-hop, c)
				for p := range min(2, cols-c) {
					for f, v := range s.sm[p] {
						sums[k][f] += float64(v)
					}
					counts[k]++
				}
			}
		})
		var total [n]float64
		cnt := 0
		for k := range half {
			for f, v := range sums[k] {
				total[f] += v
			}
			cnt += counts[k]
		}
		for f := range base {
			base[f] = float32(float64(floor*total[f]) / float64(cnt))
		}
	}
	out := into
	if out == nil {
		out = make([]float32, w*h)
	} else {
		out = out[:w*h]
		clear(out)
	}
	for parity := range 2 {
		d.parallel((rows-parity+1)/2, func(k int) {
			by := (2*k+parity)*hop - hop
			s := newWhitener()
			for c := 0; c < cols; c += 2 {
				s.load(f, by, c)
				s.even(&base)
				s.a[0] = 0
				fft32(s.a, s.col, f.plan, true)
				for p := range min(2, cols-c) {
					s.lay(f, out, by, (c+p)*hop-hop, p)
				}
			}
		})
	}
	return out
}

// block is a localBlock x localBlock array.
type block [localBlock * localBlock]float32

// blocks is what localWhiten takes its blocks from: y, h rows of w, in cols
// blocks across, and the window.
type blocks struct {
	y          []float32
	w, h, cols int
	win        [localBlock]float64
	plan       *fftPlan
}

// whitener is a goroutine's storage for localWhiten.
type whitener struct {
	a, b, col []complex64
	blk, sm   [2]block
	mag       [2]block
	tmp       block
}

// takeCols is how many columns two blocks side by side span.
const takeCols = localBlock + localBlock/2

func newWhitener() *whitener {
	const n = localBlock * localBlock
	all := make([]complex64, 2*n+fftCols*localBlock)
	return &whitener{a: all[:n:n], b: all[n : 2*n : 2*n], col: all[2*n:]}
}

// load transforms blocks c and c+1 of the row of blocks from by (none
// past the last), their means out, windowed, and leaves in s.sm their
// smoothed magnitudes: the two spectra, each twice its size, are X[f] =
// Z[f] + conj(Z[-f]) and Y[f] = -i (Z[f] - conj(Z[-f])).
func (s *whitener) load(f *blocks, by, c int) {
	const bs, hop, n = localBlock, localBlock / 2, localBlock * localBlock
	var mean [2]float64
	if x := c*hop - hop; c+1 < f.cols && x >= 0 && x+hop+bs <= f.w && by >= 0 && by+bs <= f.h {
		// Both blocks whole in the picture: its rows as they are, and the
		// two sums side by side, each in the order of its rows.
		var m0, m1 float64
		for j := range bs {
			row := f.y[(by+j)*f.w+x:][:takeCols]
			copy(s.blk[0][j*bs:][:bs], row)
			copy(s.blk[1][j*bs:][:bs], row[hop:])
			for i, v := range row[:bs] {
				m0 += float64(v)
				m1 += float64(row[hop+i])
			}
		}
		mean[0], mean[1] = m0, m1
	} else {
		for p := range 2 {
			if c+p == f.cols {
				clear(s.blk[p][:])
				continue
			}
			bx := (c+p)*hop - hop
			for j := range bs {
				src := f.y[mirror(by+j, f.h)*f.w:][:f.w]
				for i := range bs {
					v := src[mirror(bx+i, f.w)]
					s.blk[p][j*bs+i] = v
					mean[p] += float64(v)
				}
			}
		}
	}
	mean[0], mean[1] = float64(mean[0]/n), float64(mean[1]/n)
	s.spectra(&mean, f)
}

// spectra is load from the blocks taken (s.blk) and their means on.
func (s *whitener) spectra(mean *[2]float64, f *blocks) {
	const bs = localBlock
	if useSIMD {
		shapeSIMD(&s.a[0], &s.blk, mean, &f.win)
	} else {
		for j := range bs {
			for i := range bs {
				k := j*bs + i
				u, v := float64(s.blk[0][k])-mean[0], float64(s.blk[1][k])-mean[1]
				s.a[k] = complex(float32(float64(float64(u*f.win[j])*f.win[i])), float32(float64(float64(v*f.win[j])*f.win[i])))
			}
		}
	}
	fft32(s.a, s.col, f.plan, false)
	if useSIMD {
		sizesSIMD(&s.mag, &s.a[0])
	} else {
		for f, z := range s.a {
			g := (bs-f/bs)%bs*bs + (bs-f%bs)%bs
			zr, zi, gr, gi := real(z), imag(z), real(s.a[g]), imag(s.a[g])
			re, im := zr+gr, zi-gi
			s.mag[0][f] = float32(math.Sqrt(float64(float32(re*re) + float32(im*im))))
			re, im = zi+gi, gr-zr
			s.mag[1][f] = float32(math.Sqrt(float64(float32(re*re) + float32(im*im))))
		}
	}
	for p := range 2 {
		box3Wrap(&s.sm[p], &s.mag[p], &s.tmp)
	}
}

// even divides each block's spectrum by its own magnitudes, smoothed, plus
// base (the division keeps each one's symmetry, so they come back apart),
// as X + i Y.
func (s *whitener) even(base *block) {
	const bs = localBlock
	if useSIMD {
		evenSIMD(&s.b[0], &s.a[0], &s.sm, base)
	} else {
		for f, z := range s.a {
			g := (bs-f/bs)%bs*bs + (bs-f%bs)%bs
			zr, zi, gr, gi := real(z), imag(z), real(s.a[g]), imag(s.a[g])
			sx, sy := s.sm[0][f]+base[f]+1e-9, s.sm[1][f]+base[f]+1e-9
			xr, xi, yr, yi := (zr+gr)/sx, (zi-gi)/sx, (zi+gi)/sy, (gr-zr)/sy
			s.b[f] = complex(xr-yi, xi+yr)
		}
	}
	s.a, s.b = s.b, s.a
}

// lay adds block p of the two, windowed again, to out at row by and column
// bx, what there is of it.
func (s *whitener) lay(f *blocks, out []float32, by, bx, p int) {
	const bs = localBlock
	w, h, a := f.w, f.h, s.a
	if useSIMD && bx >= 0 && bx+bs <= w && by >= 0 && by+bs <= h {
		if o := &out[by*w+bx]; p == 0 {
			layRealSIMD(o, 4*w, &a[0], &f.win)
		} else {
			layImagSIMD(o, 4*w, &a[0], &f.win)
		}
		return
	}
	for j := range bs {
		yy := by + j
		if yy < 0 || yy >= h {
			continue
		}
		row := out[yy*w:][:w]
		for i := max(0, -bx); i < min(bs, w-bx); i++ {
			v := real(a[j*bs+i])
			if p == 1 {
				v = imag(a[j*bs+i])
			}
			row[bx+i] = float32(float64(row[bx+i]) + float64(float64(float64(v)*f.win[j])*f.win[i]))
		}
	}
}

// fft32 is the 2-D DFT of a localBlock x localBlock array, in place, by
// plan (of localBlock), by way of col (fftCols * localBlock); inverse
// without the 1/n.
func fft32(a, col []complex64, plan *fftPlan, inverse bool) {
	const bs = localBlock
	if useSIMD {
		for i := 0; i < bs; i += fftCols {
			plan.rowsAt(a, col, i, bs, inverse)
		}
		for i := 0; i < bs; i += fftCols {
			plan.colsAt(a, col, i, bs, bs, inverse)
		}
		return
	}
	for y := range bs {
		plan.transform(a[y*bs:], inverse)
	}
	col = col[:bs]
	for x := range bs {
		for y := range bs {
			col[y] = a[y*bs+x]
		}
		plan.transform(col, inverse)
		for y := range bs {
			a[y*bs+x] = col[y]
		}
	}
}

// box3Wrap is the mean of v over 3 x 3 around each place of a localBlock x
// localBlock array, wrapping round, by way of tmp.
func box3Wrap(dst, v, tmp *block) {
	const bs = localBlock
	if useSIMD {
		box3SIMD(dst, v, tmp, 9)
		return
	}
	for y := range bs {
		r := v[y*bs:][:bs]
		t := tmp[y*bs:][:bs]
		t[0] = r[bs-1] + r[0] + r[1]
		for x := 1; x < bs-1; x++ {
			t[x] = r[x-1] + r[x] + r[x+1]
		}
		t[bs-1] = r[bs-2] + r[bs-1] + r[0]
	}
	for y := range bs {
		u, m, l := tmp[(y+bs-1)%bs*bs:][:bs], tmp[y*bs:][:bs], tmp[(y+1)%bs*bs:][:bs]
		o := dst[y*bs:][:bs]
		for x := range bs {
			o[x] = (u[x] + m[x] + l[x]) / 9
		}
	}
}

// mirror brings i into [0, n) by reflecting it at the ends (n > 0).
func mirror(i, n int) int {
	for i < 0 || i >= n {
		if i < 0 {
			i = -i - 1
		}
		if i >= n {
			i = 2*n - 1 - i
		}
	}
	return i
}

// spectrum returns the magnitude of y's spectrum (hp x wp, y windowed and
// padded to powers of two) over its mean around each frequency, 15 x 15
// (whitened), as a half map, in the first half of the transform's memory, and the other
// half, as many float32s, for the caller (rather than garbage for the
// collector to catch up with). y is d.h rows of d.w values, stride apart.
func (d *detector) spectrum(y []float32, stride int) (mag, rest []float32) {
	w, h := d.w, d.h
	d.hp, d.wp = pow2(h), pow2(w)
	var mean float64
	for j := range h {
		for _, v := range y[j*stride:][:w] {
			mean += float64(v)
		}
	}
	mean /= float64(w * h)
	ty, tx := tukey(h), tukey(w)
	// A window's own memory when it is given one (see perspective).
	n := d.hp * halfRow(d.wp)
	a := d.specBuf
	if cap(a) >= n {
		a = a[:n]
		clear(a)
	} else {
		a = make([]complex64, n)
	}
	fftHalf(a, h, d.hp, d.wp, func(dst []complex64, j int) {
		for i, v := range y[j*stride:][:w] {
			dst[i] = complex(float32(float64((float64(v)-mean)*ty[j])*tx[i]), 0)
		}
	}, d.par)
	// The magnitudes over the transform, as float32s: the one at i goes
	// where a[i/2] was, which has been read by then.
	f := unsafe.Slice((*float32)(unsafe.Pointer(unsafe.SliceData(a))), 2*n)
	white, rest := f[:n:n], f[n:]
	for i := range n {
		v := a[i]
		re, im := real(v), imag(v)
		white[i] = float32(math.Sqrt(float64(float32(re*re) + float32(im*im))))
	}
	sm := boxHalf(rest, white, d.wp, d.hp, whitenRadius)
	for i := range white {
		white[i] /= sm[i] + 1e-9
	}
	white[0] = 0
	return white, rest
}

// tukey is a window that is flat but for 5% at each end.
func tukey(n int) []float64 {
	t := make([]float64, n)
	m := n / 20
	for i := range t {
		t[i] = 1
		if i < m {
			t[i] = 0.5 * (1 - math.Cos(math.Pi*float64(i)/float64(m)))
		} else if i >= n-m {
			t[i] = 0.5 * (1 - math.Cos(math.Pi*float64(n-1-i)/float64(m)))
		}
	}
	return t
}

// searchClip is the most one of the reference's frequencies adds to a
// tiling's score in search, in medians of the spectrum: a photograph of a
// screen has a few very strong peaks (its moiré), which a tiling that
// meets them would otherwise score higher by than the mark's own, middling
// at every frequency. (Measured with 3 keys on the 24 Kodak photographs
// marked at Strength 0.75, after the 18 attacks made with Pillow: 1262
// readings of 1296 against 1257 without, photographed off a screen 67
// against 62, the rest the same; on 5 other pictures after 13 attacks 166
// against 162. At most 5, 8 and 12: 1262, 1261 and 1261, 164, 163 and
// 163; 3 read 168 of the 5 pictures, but 2 fails some of them untouched.)
const searchClip = 4

// candidate is a size and angle of the tiling.
type candidate struct {
	z, period, angle, flip float64
}

// search scores every period (log steps of 1.2%) and angle (0.4 degree
// steps), the tiling mirrored or not, by the summed spectrum at the
// reference's frequencies, and returns the four best apart from each
// other. (The spectrum as it is, interpolated, rather than its largest
// over 3 x 3 bins, read 4 more marks of 330 with the 22 attacks on 5
// pictures with 3 keys, the screen mark 5 more, but 3 fewer of the 24 Kodak
// photographs of a screen made with Pillow, whose peaks spread more.)
// Each frequency counts at most searchClip.
func (d *detector) search() []candidate {
	maxK := 0.0
	for _, f := range d.p.ref {
		maxK = max(maxK, math.Hypot(float64(f[0]), float64(f[1])))
	}
	// The smallest tile looked for puts the reference's highest frequency
	// at 0.4 cycles a pixel; in a small picture, at the Nyquist frequency,
	// for the tiles of chips of a pixel (smallSide) made smaller still.
	// (Measured on the Kodak pictures made 448 x 299 and then reduced to
	// 75%: 23 of 24 read against 6. In a large picture the smaller tiles
	// only add false ones to place: a picture without a mark took 21% longer
	// to search.)
	cycles := 2.5
	if min(d.w, d.h) < 400 {
		cycles = 2.0
	}
	pmin, pmax := max(16, cycles*maxK), 1.2*float64(min(d.w, d.h))
	var periods []float64
	for lp := math.Log(pmin); lp < math.Log(pmax); lp += 0.012 {
		periods = append(periods, math.Exp(lp))
	}
	const na = 450
	var out []candidate
	ref := d.newRefs()
	// Every score is written for each way round: one table for both.
	sc := make([]float64, len(periods)*na)
	for _, flip := range [2]float64{1, -1} {
		for ai := range na {
			s, c := math.Sincos(float64(ai) * math.Pi / na)
			for i, f := range d.p.ref {
				ky, kx := flip*float64(f[0]), float64(f[1])
				ref.ky[i] = float64(c*ky) + float64(s*kx)
				ref.kx[i] = float64(c*kx) - float64(s*ky)
			}
			for pi, p := range periods {
				for i, k := range ref.ky {
					ref.fy[i], ref.fx[i] = k/p, ref.kx[i]/p
				}
				var v float64
				for _, u := range ref.sample(d.magMax, d.wp, d.hp) {
					v += min(u, searchClip)
				}
				sc[pi*na+ai] = v
			}
		}
		var mean, sq float64
		for _, v := range sc {
			mean += v
		}
		mean = float64(mean / float64(len(sc)))
		for _, v := range sc {
			sq += float64((v - mean) * (v - mean))
		}
		std := math.Sqrt(sq/float64(len(sc))) + 1e-12
		for range 4 {
			best := -1
			for i, v := range sc {
				if !math.IsInf(v, -1) && (best < 0 || v > sc[best]) {
					best = i
				}
			}
			if best < 0 {
				break
			}
			pi, ai := best/na, best%na
			out = append(out, candidate{z: (sc[best] - mean) / std, period: periods[pi], angle: float64(ai) * math.Pi / na, flip: flip})
			for p := max(0, pi-4); p <= min(len(periods)-1, pi+4); p++ {
				for a := ai - 6; a <= ai+6; a++ {
					sc[p*na+mod(a, na)] = math.Inf(-1)
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b candidate) int {
		if a.z > b.z {
			return -1
		}
		if a.z < b.z {
			return 1
		}
		return 0
	})
	return out[:min(4, len(out))]
}

// mat2 maps a reference frequency (ky, kx), in cycles per tile, to one in
// the picture (fy, fx), in cycles per pixel.
type mat2 [2][2]float64

func (B mat2) apply(ky, kx float64) (float64, float64) {
	return float64(B[0][0]*ky) + float64(B[0][1]*kx), float64(B[1][0]*ky) + float64(B[1][1]*kx)
}

// refs is storage for the reference's frequencies: turned (ky, kx), in the
// picture (fy, fx), and the spectrum there.
type refs struct {
	ky, kx, fy, fx, at []float64
}

func (d *detector) newRefs() *refs {
	n := len(d.p.ref)
	all := make([]float64, 5*n)
	return &refs{all[:n:n], all[n : 2*n : 2*n], all[2*n : 3*n : 3*n], all[3*n : 4*n : 4*n], all[4*n:]}
}

// sample is the h x w map m is the half map of at each fy, fx.
func (r *refs) sample(m []float32, w, h int) []float64 {
	i := 0
	if n := len(r.at) &^ 3; useSIMD && n > 0 {
		_ = m[halfRow(w)*h-1]
		sampleSIMD(&r.at[0], &m[0], w, h, halfRow(w), &r.fy[0], &r.fx[0], n)
		i = n
	}
	for ; i < len(r.at); i++ {
		r.at[i] = sample(m, w, h, r.fy[i], r.fx[i])
	}
	return r.at
}

func (d *detector) score(m []float32, B mat2, r *refs) float64 {
	for i, f := range d.p.ref {
		r.fy[i], r.fx[i] = B.apply(float64(f[0]), float64(f[1]))
	}
	var v float64
	for _, u := range r.sample(m, d.wp, d.hp) {
		v += u
	}
	return v
}

// polish improves a candidate by coordinate ascent of the reference's
// summed spectrum, lightly smoothed.
func (d *detector) polish(c candidate) mat2 {
	s, co := math.Sincos(c.angle)
	B := mat2{{co * c.flip / c.period, s / c.period}, {-s * c.flip / c.period, co / c.period}}
	r := d.newRefs()
	cur := d.score(d.magBox, B, r)
	scale := max(math.Abs(B[0][0]), math.Abs(B[0][1]), math.Abs(B[1][0]), math.Abs(B[1][1]))
	for _, step := range [...]float64{0.004, 0.0015, 0.0005, 0.00015} {
		for improved := true; improved; {
			improved = false
			for i := range 2 {
				for j := range 2 {
					for _, sgn := range [2]float64{1, -1} {
						T := B
						T[i][j] += float64(sgn * step * scale)
						if v := d.score(d.magBox, T, r); v > cur {
							B, cur, improved = T, v, true
						}
					}
				}
			}
		}
	}
	return B
}

// lsq fits B by least squares to the reference peaks found within two
// bins of where B puts them, each to a fraction of a bin; those under
// twice the background are left out.
func (d *detector) lsq(B mat2) (mat2, bool) {
	hp, wp := d.hp, d.wp
	at := func(y, x int) float64 { return float64(halfAt(d.mag, wp, hp, y, x)) }
	for range 3 {
		var kk [2][2]float64 // sum w k k^T
		var kf [2][2]float64 // sum w k f^T
		n := 0
		for _, f := range d.p.ref {
			ky, kx := float64(f[0]), float64(f[1])
			fy, fx := B.apply(ky, kx)
			iy, ix := int(math.Round(fy*float64(hp))), int(math.Round(fx*float64(wp)))
			best, py, px := -1.0, 0, 0
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					if v := at(iy+dy, ix+dx); v > best {
						best, py, px = v, iy+dy, ix+dx
					}
				}
			}
			if best < 2 {
				continue
			}
			sy := parabola(best, at(py-1, px), at(py+1, px))
			sx := parabola(best, at(py, px-1), at(py, px+1))
			gy, gx := (float64(py)+sy)/float64(hp), (float64(px)+sx)/float64(wp)
			wt := math.Sqrt(best)
			k := [2]float64{ky, kx}
			g := [2]float64{gy, gx}
			for a := range 2 {
				for b := range 2 {
					kk[a][b] += float64(float64(wt*k[a]) * k[b])
					kf[a][b] += float64(float64(wt*k[a]) * g[b])
				}
			}
			n++
		}
		if n < 6 {
			return B, false
		}
		det := float64(kk[0][0]*kk[1][1]) - float64(kk[0][1]*kk[1][0])
		if math.Abs(det) < 1e-12 {
			return B, false
		}
		// Bt = kk^-1 kf; B is its transpose.
		inv := [2][2]float64{{kk[1][1] / det, -kk[0][1] / det}, {-kk[1][0] / det, kk[0][0] / det}}
		for a := range 2 {
			for b := range 2 {
				B[b][a] = float64(inv[a][0]*kf[0][b]) + float64(inv[a][1]*kf[1][b])
			}
		}
	}
	return B, true
}

// parabola is where the peak of a parabola through three samples is,
// relative to the middle one.
func parabola(c, l, r float64) float64 {
	den := l - float64(2*c) + r
	if den == 0 {
		return 0
	}
	return 0.5 * (l - r) / den
}

// sample is the map m is the half map of (h x w, powers of two) at a
// frequency, bilinear, wrapping.
func sample(m []float32, w, h int, fy, fx float64) float64 {
	y, x := float64(fy*float64(h)), float64(fx*float64(w))
	y0, x0 := math.Floor(y), math.Floor(x)
	dy, dx := y-y0, x-x0
	iy, ix, step := int(y0)&(h-1), int(x0)&(w-1), 1
	if ix >= w/2 {
		// The mirror place, where the next ones are the ones before.
		iy, ix, step = -iy&(h-1), w-ix, -1
	}
	iy1, ix1, q := (iy+step)&(h-1), ix+step, halfRow(w)
	a := float64(float64(m[iy*q+ix])*(1-dx)) + float64(float64(m[iy*q+ix1])*dx)
	b := float64(float64(m[iy1*q+ix])*(1-dx)) + float64(float64(m[iy1*q+ix1])*dx)
	return float64(a*(1-dy)) + float64(b*dy)
}

// median is that of up to 200000 values of v, evenly spread.
func median(v []float32) float64 {
	step := max(1, len(v)/200000)
	var m [1]float32
	ranked(m[:], v, step, []int{(len(v) + step - 1) / step / 2})
	return float64(m[0])
}
