package vp8lenc

import (
	"io"
	"math"

	"github.com/whhhh1500/goimgtools/pipeline"
)

const (
	kindARGB  = iota // colour pixels, subtract green if it helps
	kindGray         // gray pixels: subtract green always, the stream only carries green
	kindIndex        // colour indexing transform, the stream carries indices in green
)

// bandRows is how many rows a variant collects before it transforms them:
// enough for a fair sample when subtract green is decided on the first
// band, at least 32768 pixels but no more than 64 rows.
func bandRows(w, h int64) int64 {
	return min(h, max(16, min(64, (32768+w-1)/w)))
}

// frontend is one variant of pass one: it turns image rows into the pixel
// stream the entropy coder sees (transforms applied) and feeds it to its
// tokenizer, whose tokens go to its own spill.
type frontend struct {
	e     *encoder
	kind  int
	pred  bool
	exact bool // lossless when the others are near-lossless (spec.exact)
	w, h  int
	sw    int   // width of the stream (smaller than w when indices are packed)
	total int64 // pixels in the stream
	fed   int   // rows received

	// Rows are collected in a band when the predictor needs whole block
	// rows, or when subtract green is still to be decided.
	banded  bool
	bits    uint // log2 of the predictor block size
	tw, th  int
	maxRows int
	band    []uint32 // row 0: the last row of the previous band; then up to maxRows rows
	nrows   int
	y0      int // image row of band row 1
	modes   []uint8
	sg      bool
	sgKnown bool
	modeSet []uint8 // the predictors tried
	// With the cross-color transform: its multipliers by block, and what
	// chooses them.
	cross    bool
	cbits    uint // log2 of its block size
	ctw, cth int
	ccodes   []uint32
	cc       *crossColor
	res      []uint32
	// With the predictor: the band's residuals, and a row of scratch for
	// each of its block rows (see flush; three rows and two pixels when
	// the variant may change pixels).
	resBand []uint32
	tmps    [][]uint32
	// What the variant may change (near-lossless, transparent pixels),
	// with the predictor: for near-lossless, the band rows' largest
	// differences with their neighbours, and the last row of the band
	// before as it came.
	ls       lossy
	maxDiffs []uint8
	origPrev []uint32
	// With near-lossless, the band waits for the row below its last
	// (pending), which ahead holds until the band has gone.
	ahead   []uint32
	pending bool

	// colour indexing
	palette []uint32
	remap   []uint8 // probe index -> palette index, nil for identity
	idx     []byte  // a row of remapped indices
	xbits   uint

	tok    *tokenizer
	tokens *pipeline.Spill
	// For small images, the same pixels are also coded with matches only
	// at distance 1 and a row up, taken greedily (processRLE), and the
	// smaller of the two streams is kept: on icons and drawings of few
	// colours, the cheap codes of those two distances can beat the best
	// matches found anywhere (an icon 4% smaller).
	rleTok    *tokenizer
	rleTokens *pipeline.Spill
	hi        uint32 // alpha, red and blue of the stream's 1-byte literals

	// What start makes the tokenizers with: their windows (rleWindow 0: no
	// second stream) and the searchers of the optimal parse, if it searches
	// on several cores.
	window, rleWindow int
	searchers         int
	lit1              bool
	raw               bool     // without the predictor and the colour table
	sg0, sgKnown0     bool     // sg and sgKnown before the first row
	started           bool     // start was called
	ended, finished   bool     // and so were end and finish
	parked            bool     // see park
	at                standing // where it was when it was parked

	mem     int64 // budget held
	passOne int64 // the part of mem pass two does not need
	bufMem  int64 // the tokenizer's pixel buffer, needed in pass two with a colour cache
	closed  bool
}

func (f *frontend) reserve(n int64, what string) error {
	if err := f.e.reserve(n, what); err != nil {
		return err
	}
	f.mem += n
	return nil
}

// close frees everything the variant holds.
func (f *frontend) close() {
	if f.closed {
		return
	}
	f.closed = true
	if f.tokens != nil {
		f.tokens.Close()
		f.tokens = nil
	}
	if f.rleTokens != nil {
		f.rleTokens.Close()
		f.rleTokens = nil
	}
	f.free()
	f.freeResult()
	f.e.unreserve(f.mem)
	f.mem = 0
}

// freeResult gives back what pass two needs of a variant beside its tokens.
func (f *frontend) freeResult() {
	putAs(f.e.mem, f.modes)
	f.e.mem.put(f.ccodes)
	for _, t := range []*tokenizer{f.tok, f.rleTok} {
		if t != nil {
			f.e.mem.putStats(t.st)
		}
	}
	f.tok, f.rleTok, f.modes, f.ccodes, f.cc = nil, nil, nil, nil, nil
}

// free gives back the buffers of pass one.
func (f *frontend) free() {
	putAs(f.e.mem, f.maxDiffs)
	f.e.mem.put(f.band, f.resBand, f.res)
	f.e.mem.put(f.tmps...)
	f.band, f.res, f.resBand, f.tmps = nil, nil, nil, nil
	f.maxDiffs, f.origPrev, f.ahead = nil, nil, nil
	if f.tok != nil {
		f.tok.free()
	}
	if f.rleTok != nil {
		f.rleTok.free()
	}
}

// park gives back the memory of a variant that has lost the trial (see
// race.try) but whose tokens stay, should it be needed after all: started
// again, and given the same rows, it makes the same tokens, of which those
// already stored are left out.
func (f *frontend) park() {
	f.at = f.standing()
	f.parked = true
	f.free()
	f.freeResult()
	var b [1]byte
	for _, s := range []*pipeline.Spill{f.tokens, f.rleTokens} {
		if s != nil && s.Size() > 0 {
			s.ReadAt(b[:], 0) // its write buffer goes to the next variant; an error comes again
		}
	}
}

// standing is how far a variant is, and what it has coded so far comes to.
type standing struct {
	done int
	bits float64
}

func (f *frontend) standing() standing {
	if f.parked {
		return f.at
	}
	s := standing{f.tok.cur, f.tok.st.estimate()}
	if f.cc != nil {
		s.bits += f.cc.bits()
	}
	return s
}

// tokenSink writes to a spill but for the first skip bytes, which it has.
type tokenSink struct {
	s    *pipeline.Spill
	skip int64
}

func (t *tokenSink) Write(p []byte) (int, error) {
	n := len(p)
	k := min(int64(n), t.skip)
	t.skip -= k
	if p = p[k:]; len(p) == 0 {
		return n, nil
	}
	m, err := t.s.Write(p)
	return int(k) + m, err
}

// maxBlocks bounds the number of predictor blocks, whose modes are held in
// memory (a byte each in pass one, about ten when they are coded).
const maxBlocks = 400 << 10

// predictorBits picks the block size of the predictor: as small as the
// format allows (4x4) while the number of blocks stays reasonable. Small
// blocks follow the image closely and their modes cost little to code.
func predictorBits(w, h int64, least uint) uint {
	bits := least
	for bits < 9 && ((w+1<<bits-1)>>bits)*((h+1<<bits-1)>>bits) > maxBlocks {
		bits++
	}
	return bits
}

// newFrontend sets a variant up: it settles its sizes and reserves its
// memory, which start then takes. share is the number of variants that still
// have to fit in the budget, this one included.
func (e *encoder) newFrontend(s spec, palette []uint32, share int) (*frontend, error) {
	f := &frontend{e: e, kind: s.kind, pred: s.pred, cross: s.cross && s.pred && s.kind == kindARGB, w: e.w, h: e.h, sw: e.w, modeSet: e.p.modes, exact: s.exact}
	if s.simple {
		f.modeSet = modesFast
	}
	e.fes = append(e.fes, f)
	if err := f.init(palette, s.sg, int64(share)); err != nil {
		f.close()
		return nil, err
	}
	return f, nil
}

func (f *frontend) init(palette []uint32, sg int, share int64) error {
	e := f.e
	h := int64(e.h)
	if f.kind == kindIndex {
		f.palette = palette
		switch n := len(palette); {
		case n <= 2:
			f.xbits = 3
		case n <= 4:
			f.xbits = 2
		case n <= 16:
			f.xbits = 1
		}
		f.sw = (e.w + 1<<f.xbits - 1) >> f.xbits
		if f.pred {
			// Similar colours get close indices, so indices can be predicted.
			f.palette, f.remap = reorder(palette, orderBy(palette, brightness))
		} else {
			var err error
			if f.palette, f.remap, err = e.cheapestPalette(palette); err != nil {
				return err
			}
		}
	}
	sw := int64(f.sw)
	f.total = sw * h
	f.sg = f.kind == kindGray || f.kind == kindARGB && sg == sgOn
	f.sgKnown = f.kind != kindARGB || sg != sgAuto
	// Rows go through the band when the predictor follows; a variant that
	// may yet have to decide on subtract green has one too.
	f.banded = f.pred || f.kind == kindARGB

	rows := sw * 4 // res
	if f.remap != nil {
		rows += int64(e.w)
	}
	if f.banded {
		f.maxRows = int(bandRows(sw, h))
		if f.pred {
			tiles := func(b uint) int64 { return ((sw + 1<<b - 1) >> b) * ((h + 1<<b - 1) >> b) }
			least := uint(2)
			if f.kind != kindARGB || e.nearLossless >= 2 && !f.exact {
				// Single-channel residuals are cheap, and so are those
				// rounded by 4 and more: modes weigh more (with blocks of
				// 8x8 pixels 23 photographs, screenshots and drawings 0.24%
				// smaller than with 4x4, a photograph 1.6%; rounded by 2,
				// 0.5% larger on photographs).
				least = 3
			}
			if e.p.predBits > 0 {
				least = max(least, e.p.predBits)
			}
			bits := predictorBits(sw, h, least)
			// The band holds whole block rows; its residuals are held
			// too, and a row of scratch for each block row.
			rowsFor := func(b uint) int64 { return min(h, (bandRows(sw, h)+1<<b-1)>>b<<b) }
			bandMem := func(b uint) int64 {
				r := rowsFor(b)
				return (2*r + 1 + (r+1<<b-1)>>b) * sw * 4
			}
			for bits > 2 && bandMem(bits) > e.room()/(4*share) {
				bits--
			}
			// Pass two holds the modes as pixels while it codes them.
			for bits < 9 && tiles(bits)*4+subImageMem(tiles(bits), true) > e.room()/(4*share) {
				bits++
			}
			f.bits = bits
			f.tw, f.th = int((sw+1<<bits-1)>>bits), int((h+1<<bits-1)>>bits)
			f.maxRows = int(rowsFor(bits))
			rows += bandMem(bits) - (int64(f.maxRows)+1)*sw*4 + tiles(bits)
			if f.cross {
				// The cross-color blocks are 16x16 at least, as libwebp's
				// (finer, their multipliers cost more than they save), and
				// the band holds whole rows of them.
				f.cbits = max(bits, ccMinBits)
				f.ctw, f.cth = int((sw+1<<f.cbits-1)>>f.cbits), int((h+1<<f.cbits-1)>>f.cbits)
				if r := int(rowsFor(f.cbits)); r != f.maxRows {
					rows += int64(r-f.maxRows) * (2*sw*4 + sw*4/int64(1<<bits))
					f.maxRows = r
				}
				rows += sw*4 + tiles(f.cbits)*4 + ccBytes
			}
			if f.kind != kindIndex {
				q := 1 << e.nearLossless
				if f.exact {
					q = 1
				}
				f.ls = lossy{q: q, gray: f.kind == kindGray, clean: e.clean && f.kind == kindARGB}
			}
			if f.ls.on() {
				blocks := int64(f.maxRows+1<<bits-1) >> bits
				rows += blocks * (2*sw + 2) * 4
				if f.ls.q > 1 {
					rows += int64(f.maxRows)*sw + 2*sw*4
				}
			}
		}
		rows += int64(f.maxRows+1) * sw * 4
	}
	if err := f.reserve(rows, "webp transform rows"); err != nil {
		return err
	}
	f.passOne = rows
	if f.pred {
		f.passOne -= int64(f.tw * f.th)
	}
	if f.cross {
		f.passOne -= int64(f.ctw*f.cth) * 4
	}

	window := e.p.window
	if f.pred {
		window = e.p.predWin
	}
	for window > 16 && int64(window/2) >= f.total {
		window /= 2
	}
	mem := func(win int) (buf, hash int64) {
		nbuf, nhead, nprev := tokenizerSizes(f.total, win)
		return int64(nbuf) * 4, int64(nhead+nprev) * 4
	}
	for window > 4096 {
		b, hs := mem(window)
		if b+hs <= e.room()/(2*share) {
			break
		}
		window /= 2
	}
	bufMem, hashMem := mem(window)
	hashMem += tokenFlush + 1024 + matchEndBytes
	if err := f.reserve(bufMem+hashMem, "webp LZ77 window"); err != nil {
		return err
	}
	f.bufMem = bufMem
	f.passOne += hashMem
	litBytes := int64(1)
	switch {
	case f.kind == kindARGB:
		litBytes = 4
	case !f.pred:
		// Untransformed gray and index pixels are opaque; residuals are not.
		f.hi = 0xff000000
	}
	f.tokens = pipeline.NewSpill(e.env)
	e.expect(f.tokens, f.total*litBytes+f.total*litBytes/255+64)
	f.window, f.lit1 = window, litBytes == 1
	f.raw = !f.pred && f.kind != kindIndex
	if f.optimal() && e.opt == nil {
		if err := e.reserve(optimalBytes, "webp optimal parse"); err != nil {
			return err
		}
		e.opt = e.mem.optimal()
	}
	if e.p.rleAlt && !f.pred && int64(e.w)*int64(e.h) <= smallMaxPixels {
		// Only for the variants without the predictor: on residuals it has
		// not been seen to pay, and the second stream is held to the end.
		// Its window need hold a row and a pixel only. It is left out when
		// memory is short: the variant does without it.
		rw := 16
		for rw <= f.sw {
			rw *= 2
		}
		rw = min(rw, window)
		nbuf, nhead, nprev := tokenizerSizes(f.total, rw)
		if need := int64(nbuf+nhead+nprev)*4 + tokenFlush + 1024 + matchEndBytes; need <= e.room()/(4*share) {
			if err := f.reserve(need, "webp LZ77 window"); err != nil {
				return err
			}
			f.rleTokens = pipeline.NewSpill(e.env)
			e.expect(f.rleTokens, f.total*litBytes+f.total*litBytes/255+64)
			f.rleWindow = rw
		}
	}
	return nil
}

// optimal reports whether the variant has the optimal parse.
func (f *frontend) optimal() bool {
	return f.e.p.optimal && !f.raw || f.e.p.optimalRaw && f.raw
}

// start makes the buffers of the variant, ready for the first row, also
// after park.
func (f *frontend) start() {
	e := f.e
	if !f.started {
		f.started, f.sg0, f.sgKnown0 = true, f.sg, f.sgKnown
	}
	f.parked = false
	f.sg, f.sgKnown = f.sg0, f.sgKnown0
	f.fed, f.nrows, f.y0, f.pending = 0, 0, 0, false
	if f.remap != nil && f.idx == nil {
		f.idx = make([]byte, e.w)
	}
	// The sizes first: its larger buffers are to be from one block, which
	// has room for the next variant's when they come back.
	nband, nres, ntmp, tmp, nmodes, ndiffs := 0, 0, 0, 0, 0, 0
	if f.banded {
		nband = (f.maxRows + 1) * f.sw
	}
	if f.pred {
		nres = f.maxRows * f.sw
		if f.cross {
			// Row 0 is the last of the band before, which the choice of
			// the multipliers looks back into.
			nres += f.sw
		}
		ntmp, tmp = (f.maxRows+1<<f.bits-1)>>f.bits, f.sw
		if f.ls.on() {
			tmp = 3*f.sw + 2
		}
		if f.ls.q > 1 {
			ndiffs = f.maxRows * f.sw
		}
		nmodes = f.tw * f.th
	}
	all := f.sw + nband + nres + ntmp*tmp + wordsOf[uint8](nmodes) + wordsOf[uint8](ndiffs) + tokenizerWords(f.total, f.window)
	if f.rleWindow > 0 {
		all += tokenizerWords(f.total, f.rleWindow)
	}
	e.mem.ensure(all)
	f.res = e.mem.get(f.sw)
	if f.banded {
		f.band = e.mem.get(nband)
	}
	if f.pred {
		if f.cross {
			f.ccodes = e.mem.get(f.ctw * f.cth)
			f.cc = &crossColor{}
		}
		f.resBand = e.mem.get(nres)
		f.tmps = make([][]uint32, ntmp)
		for i := range f.tmps {
			f.tmps[i] = e.mem.get(tmp)
		}
		if ndiffs > 0 {
			f.maxDiffs = getAs[uint8](e.mem, ndiffs)
			f.origPrev = make([]uint32, f.sw)
			f.ahead = make([]uint32, f.sw)
		}
		f.modes = getAs[uint8](e.mem, nmodes)
	}
	f.tok = newTokenizer(f.sw, f.total, f.window, nil, &tokenSink{f.tokens, f.tokens.Size()}, e.mem.newStats(e.p.cache), e.mem)
	f.tok.lit1 = f.lit1
	f.tok.chain, f.tok.nice, f.tok.lazy = e.p.chain, e.p.nice, e.p.lazy
	if f.raw {
		f.tok.chain, f.tok.nice = e.p.chainRaw, e.p.niceRaw
	}
	if f.optimal() {
		f.tok.opt, f.tok.weigh = e.opt, !f.raw
		f.tok.setBox(boxDistances(f.sw, boxCodes))
		if f.searchers > 0 {
			f.tok.saved = e.mem.get(optimalStretch)
			for range f.searchers {
				f.tok.searchers = append(f.tok.searchers, &tokenizer{ends: getAs[matchEnd](e.mem, searcherEnds)})
			}
			f.tok.par = e.env.Parallel
		}
	}
	if f.rleWindow > 0 {
		f.rleTok = newTokenizer(f.sw, f.total, f.rleWindow, nil, &tokenSink{f.rleTokens, f.rleTokens.Size()}, e.mem.newStats(e.p.cache), e.mem)
		f.rleTok.rle, f.rleTok.lit1 = true, f.lit1
	}
}

// feedRow takes the next image row as ARGB pixels.
func (f *frontend) feedRow(row []uint32) error {
	f.fed++
	if !f.banded {
		res := f.res
		for i, p := range row {
			res[i] = subGreen(p)
		}
		return f.push(res)
	}
	dst := f.ahead // the band is full and waited for this row (see rowDone)
	if !f.pending {
		dst = f.band[(1+f.nrows)*f.sw:][:f.sw]
	}
	if f.sg {
		for i, p := range row {
			dst[i] = subGreen(p)
		}
	} else {
		copy(dst, row)
	}
	if f.pending {
		if err := f.flush(); err != nil {
			return err
		}
		f.pending = false
		copy(f.band[f.sw:2*f.sw], f.ahead)
	}
	return f.rowDone()
}

// feedIndex takes the next image row as indices into the probe's colour
// table.
func (f *frontend) feedIndex(idx []byte) error {
	f.fed++
	if f.remap != nil {
		for i, v := range idx {
			f.idx[i] = f.remap[v]
		}
		idx = f.idx
	}
	dst := f.res
	if f.banded {
		dst = f.band[(1+f.nrows)*f.sw:][:f.sw]
	}
	if f.xbits == 0 {
		for i, v := range idx {
			dst[i] = 0xff000000 | uint32(v)<<8
		}
	} else {
		for i := range dst {
			dst[i] = 0xff000000
		}
		bpp, mask := uint(8)>>f.xbits, 1<<f.xbits-1
		for x, v := range idx {
			dst[x>>f.xbits] |= uint32(v) << (8 + bpp*uint(x&mask))
		}
	}
	if f.banded {
		return f.rowDone()
	}
	return f.push(dst)
}

func (f *frontend) rowDone() error {
	f.nrows++
	if f.nrows == f.maxRows || f.fed == f.h {
		if f.ls.q > 1 && f.fed < f.h {
			// Near-lossless looks at the row below each pixel: the band
			// waits for the next row.
			f.pending = true
			return nil
		}
		return f.flush()
	}
	return nil
}

// decideSG picks subtract green from the first band: it is used unless red
// and blue (their left-neighbour residuals when the predictor follows) get
// more expensive with it.
func (f *frontend) decideSG() {
	var plain, sub [2][256]uint32
	for r := 1; r <= f.nrows; r++ {
		row := f.band[r*f.sw : (r+1)*f.sw]
		for x := 1; x < len(row); x++ {
			a, b := row[x], subGreen(row[x])
			if f.pred {
				a, b = subPixels(a, row[x-1]), subPixels(b, subGreen(row[x-1]))
			}
			plain[0][a>>16&0xff]++
			plain[1][a&0xff]++
			sub[0][b>>16&0xff]++
			sub[1][b&0xff]++
		}
	}
	f.sg = entropy(sub[0][:])+entropy(sub[1][:]) <= entropy(plain[0][:])+entropy(plain[1][:])
	f.sgKnown = true
	if f.sg {
		rows := f.band[f.sw : (f.nrows+1)*f.sw]
		for i, p := range rows {
			rows[i] = subGreen(p)
		}
		if f.pending {
			for i, p := range f.ahead {
				f.ahead[i] = subGreen(p)
			}
		}
	}
}

// modeBias is the cost (1/16 bit) charged for a block whose predictor
// differs from its left neighbour's: the modes are coded too.
const modeBias = 16 * 3

// chooseModes picks, for every block of the block row made of band rows
// r0 to r1-1, the predictor that makes its residuals cheapest under the
// cost model cm. tmp is a row of scratch.
func (f *frontend) chooseModes(r0, r1 int, cm *costModel, tmp []uint32) {
	w := f.sw
	row := ((f.y0 + r0 - 1) >> f.bits) * f.tw
	left, order := uint8(255), newModeOrder()
	for tx := 0; tx < f.tw; tx++ {
		x0, x1 := max(tx<<f.bits, 1), min(w, (tx+1)<<f.bits)
		best, bestCost := 0, uint32(math.MaxUint32)
		// A block of one colour, its neighbours too, leaves the same
		// residual at every pixel: nothing under the predictors that go by
		// the neighbours, the colour less black under predictor 0. What
		// each mode costs follows without working the residuals out.
		flat := x0 < x1 && f.band[r0*w+x0-1] == f.band[r0*w+x1-1] && f.flatBlock(r0, r1, x0, x1)
		var flatCost [2]uint32
		if flat {
			v := f.band[r0*w+x0]
			flatCost = [2]uint32{cm.pixel(subPixels(v, 0xff000000)) * uint32(x1-x0), cm.pixel(0) * uint32(x1-x0)}
		}
		for k, i := range order[:len(f.modeSet)] {
			m := f.modeSet[i]
			limit := modeLimit(k, i, best, bestCost)
			var c uint32
			if m != left {
				c = modeBias
			}
			for r := r0; r < r1 && c < limit; r++ {
				if f.y0+r-1 == 0 {
					continue
				}
				if flat {
					c += flatCost[min(m, 1)]
					continue
				}
				residuals(m, f.band[r*w:(r+1)*w], f.band[(r-1)*w:r*w+1], x0, x1, tmp)
				for _, d := range tmp[x0:x1] {
					c += cm.pixel(d)
				}
			}
			if c < limit {
				best, bestCost = i, c
			}
		}
		left = f.modeSet[best]
		order.chosen(best)
		f.modes[row+tx] = left
	}
}

// flatBlock reports whether the pixels of band rows r0 to r1-1 from x0 to
// x1-1, and all the neighbours their predictors look at (the row above to
// one pixel further on both sides, the pixel on the left), are one colour.
func (f *frontend) flatBlock(r0, r1, x0, x1 int) bool {
	if x0 >= x1 {
		return false // an image one pixel wide: its only column has no block
	}
	w := f.sw
	v := f.band[r0*w+x0]
	for r := r0; r < r1; r++ {
		if f.y0+r-1 == 0 {
			continue
		}
		// The row above to x1 (for the last column that is the first pixel
		// of this row), then this row.
		for _, p := range f.band[(r-1)*w+x0-1 : (r-1)*w+x1+1] {
			if p != v {
				return false
			}
		}
		for _, p := range f.band[r*w+x0-1 : r*w+x1] {
			if p != v {
				return false
			}
		}
	}
	return true
}

// modeOrder is the order the modes of modeSet (their indices) are tried in:
// the last chosen first, so that the cost of the others soon passes its.
type modeOrder [16]int

func newModeOrder() (o modeOrder) {
	for i := range o {
		o[i] = i
	}
	return o
}

// chosen moves mode i to the front.
func (o *modeOrder) chosen(i int) {
	k := 0
	for o[k] != i {
		k++
	}
	copy(o[1:k+1], o[:k])
	o[0] = i
}

// modeLimit is what the cost of the k-th mode tried, i in modeSet, has to be
// below to take the place of the best so far: of two that cost the same the
// one earlier in modeSet is chosen, whichever was tried first.
func modeLimit(k, i, best int, bestCost uint32) uint32 {
	if k > 0 && i < best && bestCost < math.MaxUint32 {
		return bestCost + 1
	}
	return bestCost
}

// flush transforms the rows in the band and sends them on.
func (f *frontend) flush() error {
	if !f.sgKnown {
		f.decideSG()
	}
	w := f.sw
	if !f.pred {
		for r := 1; r <= f.nrows; r++ {
			if err := f.push(f.band[r*w : (r+1)*w]); err != nil {
				return err
			}
		}
		f.nrows = 0
		return nil
	}
	// The predictors of the band's block rows are chosen with the cost
	// model as the band starts, each block row on its own, and the
	// residuals of its rows are made each on its own too: at the same
	// time, with helpers. Then the rows go to the tokenizer, in order.
	cm := f.tok.cm
	env := f.e.env
	blocks := (f.nrows + 1<<f.bits - 1) >> f.bits
	off := 0
	if f.cross {
		off = w
	}
	// A variant that may change pixels makes its residuals one row after
	// the other, each from the pixels the decoder will have; when it would
	// change nothing in the band (cleaning transparent pixels, of which
	// there are none), as the others.
	if f.ls.q > 1 || f.ls.clean && f.bandTransparent() {
		f.ls.sg = f.sg
		if f.ls.q > 1 {
			f.computeMaxDiffs()
		}
		env.Parallel(blocks, func(i int) {
			r0 := 1 + i<<f.bits
			f.chooseModesLossy(r0, min(r0+1<<f.bits, f.nrows+1), &cm, f.tmps[i])
		})
		f.lossyResiduals(off)
		return f.sendBand(off)
	}
	env.Parallel(blocks, func(i int) {
		r0 := 1 + i<<f.bits
		f.chooseModes(r0, min(r0+1<<f.bits, f.nrows+1), &cm, f.tmps[i])
	})
	env.Parallel(f.nrows, func(i int) {
		r := i + 1
		res := f.resBand[off+i*w : off+(i+1)*w]
		cur := f.band[r*w : (r+1)*w]
		if f.y0+r-1 == 0 {
			// The first row is predicted from the left, its first pixel
			// from opaque black.
			res[0] = subPixels(cur[0], 0xff000000)
			residuals(1, cur, nil, 1, w, res)
			return
		}
		up := f.band[(r-1)*w : r*w+1]
		res[0] = subPixels(cur[0], up[0]) // the first column is predicted from above
		y := f.y0 + r - 1
		for tx, m := range f.modes[(y>>f.bits)*f.tw:][:f.tw] {
			residuals(m, cur, up, max(tx<<f.bits, 1), min(w, (tx+1)<<f.bits), res)
		}
	})
	return f.sendBand(off)
}

// sendBand puts the band's residuals (from off on in resBand) through the
// cross-color transform if the variant has it, sends them on, and starts
// the next band.
func (f *frontend) sendBand(off int) error {
	w := f.sw
	if f.cross {
		f.crossBand()
	}
	for i := 0; i < f.nrows; i++ {
		if err := f.push(f.resBand[off+i*w : off+(i+1)*w]); err != nil {
			return err
		}
	}
	copy(f.band[:w], f.band[f.nrows*w:(f.nrows+1)*w])
	f.y0 += f.nrows
	f.nrows = 0
	return nil
}

// finish ends pass one and frees what only pass one needs. The budget of the
// tokenizer's pixel buffer stays: pass two needs a ring of pixels as large as
// the window if a colour cache is used (see encoder.write).
func (f *frontend) finish() error {
	if f.finished {
		return nil
	}
	f.finished = true
	if err := f.end(); err != nil {
		return err
	}
	f.free()
	f.e.unreserve(f.passOne)
	f.mem -= f.passOne
	f.passOne = 0
	return nil
}

// end codes what is left after the last row: the part of finish that several
// variants may do at the same time.
func (f *frontend) end() error {
	if f.ended {
		return nil
	}
	f.ended = true
	if f.fed != f.h {
		return io.ErrUnexpectedEOF
	}
	if err := f.tok.finish(); err != nil {
		return err
	}
	if f.rleTok != nil {
		return f.rleTok.finish()
	}
	return nil
}

// dropBuf gives up the budget of the tokenizer's pixel buffer.
func (f *frontend) dropBuf() {
	f.e.unreserve(f.bufMem)
	f.mem -= f.bufMem
	f.bufMem = 0
}

// ccMinBits is log2 of the smallest cross-color blocks.
const ccMinBits = 4

// ccBytes is the memory of a crossColor.
const ccBytes = 2*256*4 + 256*4 + 256 + 3*256*4 + 64

// crossBand chooses the multipliers of the band's blocks, in order, and
// transforms the band's residuals (rows 1 on of resBand) with them.
func (f *frontend) crossBand() {
	w := f.sw
	buf := f.resBand
	lowest := 0
	if f.y0 == 0 {
		lowest = w // no row before the first
	}
	var rows [][]uint32
	cb := f.cbits
	for r0 := 1; r0 <= f.nrows; r0 += 1 << cb {
		r1 := min(r0+1<<cb, f.nrows+1)
		ty := (f.y0 + r0 - 1) >> cb
		rows = rows[:0]
		for r := r0; r < r1; r++ {
			rows = append(rows, buf[r*w:(r+1)*w])
		}
		for tx := 0; tx < f.ctw; tx++ {
			x0, x1 := tx<<cb, min(w, (tx+1)<<cb)
			var up multipliers
			if ty > 0 {
				up = multipliersOf(f.ccodes[(ty-1)*f.ctw+tx])
			}
			m := f.cc.choose(rows, x0, x1, up)
			f.ccodes[ty*f.ctw+tx] = m.code()
			for _, r := range rows {
				m.apply(r[x0:x1])
			}
			f.cc.accumulate(buf, w, lowest, r0, r1, x0, x1)
		}
	}
	copy(buf[:w], buf[f.nrows*w:(f.nrows+1)*w])
}

// push hands a row of the stream to the tokenizers.
func (f *frontend) push(row []uint32) error {
	if f.rleTok != nil {
		if err := f.rleTok.push(row); err != nil {
			return err
		}
	}
	return f.tok.push(row)
}

// useRLE makes the stream with runs and copies from a row up the
// variant's stream, the other's memory freed.
func (f *frontend) useRLE() {
	f.dropBuf()
	f.tokens.Close()
	f.tok, f.tokens = f.rleTok, f.rleTokens
	f.rleTok, f.rleTokens = nil, nil
}

// dropRLE frees the stream with runs and copies from a row up.
func (f *frontend) dropRLE() {
	if f.rleTokens != nil {
		f.rleTokens.Close()
	}
	f.rleTok, f.rleTokens = nil, nil
}
