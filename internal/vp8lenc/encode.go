// Package vp8lenc writes lossless WebP (VP8L, RFC 9649) from a strip source.
//
// VP8L codes the whole image as one entropy-coded stream whose prefix codes
// come before the pixel data, so the image cannot be written in one pass.
// Encode makes two:
//
//  1. The strips are transformed a block row at a time (subtract green and
//     the spatial predictor with a mode chosen per block, or a colour table
//     for images of at most 256 colours), the resulting pixel stream goes
//     through LZ77 over a sliding window of recent pixels, and the tokens
//     are appended to a pipeline.Spill (a temporary file once they do not fit
//     the memory budget) while their histograms are counted. Which
//     transforms pay off depends on the image (a photo wants the predictor,
//     a screenshot does not), so a few variants start side by side and the
//     ones that fall behind are dropped as soon as that is clear.
//  2. The tokens of the smallest variant are replayed from the spill: a few
//     times to sort the blocks of the image into groups with prefix codes
//     of their own (see meta.go), which also gives the exact size of the
//     bitstream for the RIFF header, and once more to write them as bits.
//     The colour cache is applied here too: its best size is only known
//     when pass one is over.
//
// With helpers (pipeline.Env.SetHelpers) the predictors of a band's block
// rows are chosen, and its residuals made, at the same time; the cost model
// they follow is the one at the start of the band, with or without helpers,
// so the file is the same. LZ77 and pass two stay on one goroutine.
//
// Memory is bounded by a few block rows of pixels, the LZ77 windows and
// what is kept per block (a predictor mode, a group index), whatever the
// image size.
package vp8lenc

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// Options are the encoding parameters.
type Options struct {
	// OwnBudget says that the budget is the encoder's and its source's
	// alone, so that it need not leave a part of it for other threads (see
	// encoder.room).
	OwnBudget bool
	// Effort trades speed for size: 1 is the fastest, 9 gives the smallest
	// files. Zero means the default (5).
	Effort int
	// PredictorBits, when set, is the log2 of the smallest blocks the
	// predictor is chosen for (2, blocks of 4x4 pixels, by default): larger
	// blocks suit simple images, an alpha plane, whose predictor modes
	// cost more than they save in small blocks.
	PredictorBits int
	// ChainMax, when set, is the most positions of a hash chain a match
	// search goes through, whatever the effort: the long chains of the
	// variants without the predictor (256 from the default effort), which
	// make screenshots smaller, take most of the time of an alpha plane with
	// soft edges and make it no smaller.
	ChainMax int
	// FastParse leaves out the optimal parse of effort 4 and above (the
	// matches are then chosen one after the other, as below it): several
	// times faster on large images, for files a few percent larger.
	FastParse bool
	// Clean lets fully transparent pixels take whatever colour codes
	// cheapest, as libwebp does without its exact setting: they are
	// stored as transparent black, and where the predictor follows, with
	// the colour of their prediction. Their colour cannot be seen.
	Clean bool
	// NearLossless, 1 to 5, lets the predictor round the residuals of
	// pixels that differ from their neighbours to multiples of up to
	// 1<<NearLossless (see nearlossless.go): each channel then comes back
	// within half of that of what it was. 0 keeps every pixel.
	NearLossless int
	// Keep, if set, has the working memory the encoder starts with, and is
	// left what it used. No two encodings may have it at the same time.
	Keep *Keep
}

// DefaultEffort is used when Options is nil or Effort is zero.
const DefaultEffort = 5

// maxDim is the largest width or height a VP8L header can hold.
const maxDim = 1 << 14

// params are the knobs an effort level sets.
type params struct {
	modes      []uint8 // predictor modes tried per block
	chain      int     // hash chain positions examined per match search
	nice       int     // stop searching at a match this long
	chainRaw   int     // the same for the colour variants without the predictor,
	niceRaw    int     // which screenshots take: long repeats, cheap to search
	lazy       bool
	window     int     // LZ77 window in pixels (power of two) without predictor
	predWin    int     // the same with predictor: residuals rarely repeat far back
	cache      []uint  // colour cache sizes (bits) evaluated
	variants   int     // transform variants raced against each other
	dropRatio  float64 // a variant is dropped when it is this much worse than the best
	groups     int     // most Huffman groups an image is split into
	groupSizes []uint  // log2 of the block sizes of the entropy image tried
	groupBytes []int   // bytes of output per Huffman group at most, each tried
	groupIter  int     // refinement replays after the first grouping
	optimal    bool    // the optimal parse for the predictor and colour table variants
	optimalRaw bool    // and for the others
	predBits   uint    // log2 of the smallest predictor blocks, if not the default
	cross      bool    // a variant with the cross-color transform, for images of many colours
	regroup    bool    // the split into Huffman groups is tried without the colour cache too
	rleAlt     bool    // each variant also codes its stream with runs and copies from a row up
}

// The predictor modes in the order they are tried; on a tie the earlier
// one wins.
var (
	modesFast = []uint8{1, 2, 11}
	modesMid  = []uint8{1, 2, 11, 12, 7, 5, 13}
	modesAll  = []uint8{1, 2, 11, 12, 13, 7, 5, 10, 9, 8, 6, 3, 4, 0}
)

// optimalEffort is the least effort with the optimal parse: at effort 4 it
// makes screenshots, drawings and game artwork up to 12% smaller (5% in
// all, against 0.2% for photographs), in 2.6 times the time, 59% of that
// of the default effort.
const optimalEffort = 4

func paramsFor(effort int) params {
	p := params{lazy: effort >= 3, variants: 5, dropRatio: 1.15, optimal: effort >= optimalEffort, optimalRaw: effort >= optimalEffort,
		cross: effort >= DefaultEffort, regroup: effort >= DefaultEffort, rleAlt: effort >= DefaultEffort}
	switch {
	case effort <= 1:
		p.modes, p.dropRatio = modesFast, 1
	case effort <= 3:
		p.modes, p.dropRatio = modesMid, 1
	case effort >= 7:
		p.modes, p.dropRatio = modesAll, 1.3
	default:
		p.modes = modesAll
	}
	p.groups = [...]int{0, 0, 8, 16, 24, 32, 48, 64, 64, 64}[effort]
	// How the image is cut into blocks for its Huffman groups matters a
	// lot, and differently for every image (one 5% smaller with blocks of
	// 8 pixels, a screenshot 4% with 32 and few groups): from the default
	// effort several sizes and numbers of groups are tried, and the
	// smallest kept.
	switch {
	case effort < DefaultEffort:
		p.groupSizes, p.groupBytes = []uint{4}, []int{3000}
	case effort < 7:
		p.groupSizes, p.groupBytes = []uint{2, 3, 4, 5}, []int{3000, 1000, 400}
	default:
		p.groupSizes, p.groupBytes = []uint{2, 3, 4, 5, 6}, []int{3000, 1000, 400, 200}
	}
	p.groupIter = [...]int{0, 0, 1, 2, 3, 4, 4, 5, 6, 8}[effort]
	p.chain = [...]int{0, 4, 8, 16, 24, 32, 48, 64, 128, 256}[effort]
	p.nice = [...]int{0, 32, 64, 128, 256, 256, 512, 1024, 4096, 4096}[effort]
	p.chainRaw, p.niceRaw = p.chain, p.nice
	if effort >= DefaultEffort {
		// Screenshots 3 to 4% smaller, in little time.
		p.chainRaw, p.niceRaw = max(p.chain, 256), 4096
	}
	p.window = 1 << [...]uint{0, 17, 17, 18, 18, 19, 19, 20, 20, 20}[effort]
	p.predWin = 1 << [...]uint{0, 15, 15, 15, 15, 16, 16, 16, 16, 16}[effort]
	switch {
	case effort <= 1:
		p.cache = []uint{10}
	case effort <= 4:
		p.cache = []uint{4, 7, 10}
	default:
		p.cache = []uint{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	}
	return p
}

// Encode writes src as a lossless WebP file: a RIFF container holding one
// VP8L chunk. The decoded image has exactly the pixels color.NRGBAModel
// gives for the source's (8-bit, non-premultiplied; 16-bit sources keep
// their high bytes).
//
// It does not close src. If it returns an error, what was written to w is
// not a valid image and must be discarded.
func Encode(w io.Writer, src pipeline.Source, o *Options) error {
	b := src.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return fmt.Errorf("goimgtools: webp: invalid image size %dx%d", b.Dx(), b.Dy())
	}
	if b.Dx() > maxDim || b.Dy() > maxDim {
		return fmt.Errorf("goimgtools: webp: image size %dx%d exceeds %dx%d", b.Dx(), b.Dy(), maxDim, maxDim)
	}
	effort := DefaultEffort
	if o != nil && o.Effort != 0 {
		if o.Effort < 1 || o.Effort > 9 {
			return errors.New("goimgtools: webp effort must be 1 to 9")
		}
		effort = o.Effort
	}
	e := &encoder{env: pipeline.EnvOf(src), out: w, w: b.Dx(), h: b.Dy(), p: paramsFor(effort), mem: new(store)}
	if o != nil && o.Keep != nil {
		e.mem = &o.Keep.s
	}
	if o != nil && o.PredictorBits > 0 {
		e.p.predBits = uint(min(max(o.PredictorBits, 2), 9))
	}
	if o != nil && o.FastParse {
		e.p.optimal, e.p.optimalRaw = false, false
	}
	if o != nil && o.ChainMax > 0 {
		e.p.chain, e.p.chainRaw = min(e.p.chain, o.ChainMax), min(e.p.chainRaw, o.ChainMax)
	}
	if o != nil {
		if o.NearLossless < 0 || o.NearLossless > 5 {
			return errors.New("goimgtools: webp near-lossless bits must be 0 to 5")
		}
		e.clean, e.nearLossless, e.ownBudget = o.Clean, o.NearLossless, o.OwnBudget
	}
	defer e.close()
	return e.encode(src)
}

type encoder struct {
	env      *pipeline.Env
	out      io.Writer
	w, h     int
	p        params
	reserved int64
	probe    *probe
	fes      []*frontend // every variant started, closed or not
	opt      *optimal    // the optimal parse, shared by the variants
	opt2     *optimal    // a second, for two at a time (see runTrial)
	gs       *grouperScratch
	mem      *store
	ring     []uint32 // see write
	replay   bool     // tests: the grouper replays the tokens every time, keeping nothing
	// Options.Clean and Options.NearLossless.
	clean        bool
	nearLossless int
	ownBudget    bool
	few          bool // at most 16 colours: the packed and the unpacked pixels race
}

func (e *encoder) reserve(n int64, what string) error {
	if err := e.env.Budget.Reserve(n, what); err != nil {
		return err
	}
	e.reserved += n
	return nil
}

func (e *encoder) unreserve(n int64) {
	e.env.Budget.Release(n)
	e.reserved -= n
}

// avail is the part of the budget nobody has reserved. With threads it
// depends on what the stages before the encoder hold at the moment: only what
// makes no difference to the file may go by it (see room).
func (e *encoder) avail() int64 { return e.env.Budget.Limit() - e.env.Budget.Used() }

// room is the part of the budget the encoder may plan with, where the plan
// shows in the file: the limit less what it holds itself and an allowance
// for everything else (the strips between threads, the write buffers of
// spills), so that it is the same whatever the other threads are doing. When
// the stages before it hold more than the allowance, or the limit is too
// small to set one aside, the plan goes by what they leave.
func (e *encoder) room() int64 {
	limit, a := e.env.Budget.Limit(), e.avail()
	if e.ownBudget || limit < 5<<20 {
		return a
	}
	others := min(limit/3, 3<<20)
	if limit >= 32<<20 {
		// What is planned is far below such a limit, but for the widest
		// images, whose plan a larger allowance would change.
		others = 1 << 20
	}
	return min(a, max(0, limit-others-e.reserved))
}

func (e *encoder) close() {
	if e.probe != nil {
		e.probe.close()
	}
	for _, f := range e.fes {
		f.close()
	}
	e.mem.put(e.ring)
	if e.gs != nil {
		e.gs.free()
	}
	for _, o := range []*optimal{e.opt, e.opt2} {
		if o != nil {
			e.mem.opts = append(e.mem.opts, o)
		}
	}
	e.mem.trim()
	e.env.Budget.Release(e.reserved)
	e.reserved = 0
}

// expect sizes a spill. Anything above 1/16 of the budget goes straight to
// a temporary file: several variants may be collecting tokens at once, and
// the point of streaming is to stay well below the limit, not at it.
func (e *encoder) expect(s *pipeline.Spill, n int64) {
	if limit := e.env.Budget.Limit(); n > limit/16 {
		n = max(n, 2*limit)
	}
	s.Expect(n)
}

func (e *encoder) encode(src pipeline.Source) error {
	rr, err := newRowReader(src)
	if err != nil {
		return err
	}
	rr.clean = e.clean
	if err := e.reserve(int64(e.w)*4, "webp row"); err != nil {
		return err
	}
	row := make([]uint32, e.w)
	var rc *race
	if rr.gray {
		// Gray needs no palette and always gains from subtract green: red
		// and blue become zero.
		if rc, err = e.newRace(nil, spec{kindGray, true, sgOn, false, false, false}, spec{kindGray, false, sgOn, false, false, false},
			spec{kindGray, true, sgOn, true, false, false}); err != nil {
			return err
		}
		for y := 0; y < e.h; y++ {
			if err := rr.next(row); err != nil {
				return err
			}
			if err := rc.feed(row, nil); err != nil {
				return err
			}
		}
	} else if rc, err = e.feedColour(rr, row); err != nil {
		return err
	}
	if err := rr.drain(); err != nil {
		return err
	}
	return e.write(rc, !(pipeline.IsOpaque(src) || rr.opaque()))
}

// feedColour runs pass one for a source that may have colour. Rows are
// first collected as indices into a growing colour table. If the image ends
// with at most 256 colours it is replayed from there, with and without the
// colour indexing transform; otherwise, as soon as a 257th colour shows up,
// the rows collected so far are replayed as ARGB and the rest of the source
// follows directly.
func (e *encoder) feedColour(rr *rowReader, row []uint32) (*race, error) {
	pr, err := e.newProbe()
	if err != nil {
		return nil, err
	}
	y := 0
	for ; y < e.h; y++ {
		if err := rr.next(row); err != nil {
			return nil, err
		}
		ok, err := pr.add(row)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
	}
	var rc *race
	paletted := y == e.h
	// Near-lossless rounds the residuals of the predictor; one variant with
	// the simple predictors stays lossless beside them, for patterns and
	// drawings whose residuals repeat exactly, which rounding breaks (a
	// pattern 86 bytes lossless, 1176 rounded). On photographs it falls
	// behind at once.
	var extra []spec
	if e.nearLossless > 0 && len(e.p.modes) != len(modesFast) {
		extra = []spec{{kindARGB, true, sgAuto, true, false, true}}
	}
	switch {
	case !paletted:
		specs := []spec{{kindARGB, true, sgOn, false, false, false}, {kindARGB, false, sgAuto, false, false, false},
			{kindARGB, true, sgOff, false, false, false}, {kindARGB, true, sgAuto, true, false, false}}
		if e.p.cross && int64(e.w)*int64(e.h) <= crossMaxPixels {
			// Without subtract green: the transform takes green from red
			// and blue itself, as much as pays (an interface picture 5.5%
			// smaller than with subtract green decided on its blank top).
			specs = append(specs, spec{kindARGB, true, sgOff, false, true, false})
		}
		if testCrossOnly {
			specs = []spec{{kindARGB, true, sgOff, false, true, false}}
		}
		rc, err = e.newRace(nil, append(specs, extra...)...)
	case pr.n <= 16:
		// Few enough colours to pack several pixels into one. The pixels
		// unpacked, without the predictor, race against them: packing
		// makes a repeat start and end on a whole symbol, which smooth
		// pictures of a few levels (an alpha plane reduced to them, a
		// mask) lose by (12 such planes 5.6% smaller, one 9%; see
		// unpackMargin).
		e.few = true
		rc, err = e.newRace(pr.pal[:pr.n], spec{kindIndex, false, sgOff, false, false, false}, spec{kindARGB, false, sgAuto, false, false, false})
	case pr.wantPalette():
		rc, err = e.newRace(pr.pal[:pr.n], append([]spec{{kindIndex, false, sgOff, false, false, false}, {kindARGB, true, sgAuto, false, false, false},
			{kindIndex, true, sgOff, false, false, false}, {kindARGB, false, sgAuto, false, false, false}, {kindARGB, true, sgAuto, true, false, false}}, extra...)...)
	default:
		rc, err = e.newRace(pr.pal[:pr.n], append([]spec{{kindARGB, true, sgAuto, false, false, false}, {kindIndex, false, sgOff, false, false, false},
			{kindIndex, true, sgOff, false, false, false}, {kindARGB, false, sgAuto, false, false, false}, {kindARGB, true, sgAuto, true, false, false}}, extra...)...)
	}
	if err != nil {
		return nil, err
	}
	if y > 0 {
		rd := pr.reader()
		if err := e.reserve(int64(e.w)*4, "webp replay row"); err != nil {
			return nil, err
		}
		tmp := make([]uint32, e.w)
		for i := 0; i < y; i++ {
			if err := rd.ReadFull(pr.idx); err != nil {
				return nil, err
			}
			if rc.wantsARGB() {
				for x, v := range pr.idx {
					tmp[x] = pr.pal[v]
				}
			}
			if err := rc.feed(tmp, pr.idx); err != nil {
				return nil, err
			}
		}
		e.unreserve(int64(e.w) * 4)
	}
	pr.close()
	if !paletted {
		// row holds the row that overflowed the colour table.
		if err := rc.feed(row, nil); err != nil {
			return nil, err
		}
		for y++; y < e.h; y++ {
			if err := rr.next(row); err != nil {
				return nil, err
			}
			if err := rc.feed(row, nil); err != nil {
				return nil, err
			}
		}
	}
	return rc, nil
}

// spec names one way of transforming the image.
type spec struct {
	kind int
	pred bool
	sg   int // subtract green: sgOn, sgOff, or sgAuto to decide on the first rows
	// simple restricts the predictor to left, top and select. The full
	// set leaves smaller residuals, but on drawings and other regular
	// images those three leave residuals that repeat, which LZ77 turns
	// into far less than the prefix codes could.
	simple bool
	// cross follows the predictor with the cross-color transform (see
	// crosscolor.go).
	cross bool
	// exact keeps the variant lossless when the others are near-lossless.
	exact bool
}

const (
	sgAuto = iota
	sgOn
	sgOff
)

// race feeds the image to several variants and drops the ones whose output
// is clearly going to be larger.
type race struct {
	e     *encoder
	alive []*frontend
	fed   int64 // image pixels fed
	next  int64 // compare when fed reaches this
	// With helpers, every row goes to the variants at the same time: they
	// share nothing then, each with its own optimal parse (the extra ones
	// held in optMem). The rows at which they are compared are the same,
	// and so is every byte.
	par    bool
	optMem int64
	errs   []error
	// The rows of the trial (see try), as pixels and, for the variants that
	// use a colour table, as indices; tryRows is how many there are to be,
	// 0 once it is over.
	rows           []uint32
	idxs           []byte
	nrows, tryRows int
}

// raceMem is the budget a variant should have to itself; with less than
// that per variant fewer are started.
const raceMem = 3 << 19

// crossMaxPixels bounds the images the cross-color variant runs for: the
// interfaces, icons and drawings it helps (up to 7% smaller) are seldom
// larger, and on a large photograph, which it does not help, the variant
// would add 2MB to the peak of memory, all variants starting together.
const crossMaxPixels = 1 << 22

// unpackMargin is how far ahead, with one Huffman group, the unpacked
// pixels of an image of at most 16 colours have to be of the packed ones to
// be written: the split into Huffman groups, which comes after, favours the
// packed ones (alpha planes at an alpha quality of 50 and 20 2.7% smaller
// with 5%, but larger than packed alone without it).
const unpackMargin = 1.05

// smallMaxPixels bounds the images whose variants also code their stream
// with runs and copies from a row up (see frontend.rleTok): icons and
// drawings, which it helps, are seldom larger.
const smallMaxPixels = 1 << 22

// testCrossOnly makes the cross-color variant the only one, for tests.
var testCrossOnly bool

// crossRaceMargin and crossPlanMargin are how far ahead the cross-color
// variant has to be: of its family in the race, and of the others when the
// smallest is written (the split into Huffman groups, which comes after,
// changes the sizes by a percent or so).
const (
	crossRaceMargin = 1.03
	crossPlanMargin = 1.01
)

// raceMinBits is the least a variant must have coded (in bits) for the
// variants to be compared.
const raceMinBits = 4 << 13

// raceFirst is the number of pixels after which variants are first compared.
const raceFirst = 1 << 18

func (e *encoder) newRace(palette []uint32, specs ...spec) (*race, error) {
	if len(e.p.modes) == len(modesFast) {
		// The full set is the simple one at this effort.
		keep := specs[:0]
		for _, s := range specs {
			if !s.simple {
				keep = append(keep, s)
			}
		}
		specs = keep
	}
	limit := e.p.variants
	for _, s := range specs {
		if s.exact {
			limit++ // beside the others, not instead of one
		}
	}
	n := min(len(specs), limit, max(1, int(e.room()/raceMem)))
	rc := &race{e: e, next: raceFirst}
	for i, s := range specs[:n] {
		f, err := e.newFrontend(s, palette, n-i)
		if err != nil {
			if i > 0 && errors.Is(err, pipeline.ErrMemoryLimit) {
				break // no room for more variants
			}
			return nil, err
		}
		rc.alive = append(rc.alive, f)
	}
	// The variants run side by side if there are helpers and the memory
	// for an optimal parse each. It is reserved after they are set up, as
	// it is freed before the Huffman groups are made, so that the budget
	// decides for them as without helpers.
	if helpers := e.env.Helpers(); helpers > 0 {
		var share []*frontend
		for _, f := range rc.alive {
			if f.optimal() {
				share = append(share, f)
			}
		}
		need := int64(max(len(share)-1, 0)) * optimalBytes
		if len(rc.alive) > 1 && need <= min(e.avail(), e.room())/4 && e.reserve(need, "webp optimal parse") == nil {
			rc.par, rc.optMem, rc.errs = true, need, make([]error, len(rc.alive))
		}
		// And the optimal parse of each searches on several cores.
		parts := min(16, 2*(helpers+1))
		for _, f := range share {
			mem := searchMem(parts)
			if mem > min(e.avail(), e.room())/4 || f.reserve(mem, "webp LZ77 search") != nil {
				break
			}
			f.passOne += mem
			f.searchers = parts
		}
	}
	// A variant with subtract green forced on is meant to run against its
	// twin without; if the twin did not fit, it decides for itself.
	for _, f := range rc.alive {
		if f.kind != kindARGB || !f.sgKnown || !f.sg {
			continue
		}
		twin := false
		for _, o := range rc.alive {
			twin = twin || o.kind == kindARGB && o.pred == f.pred && o.sgKnown && !o.sg
		}
		if !twin {
			f.sgKnown, f.sg = false, false
		}
	}
	if len(rc.alive) > 2 && !testSideBySide {
		rc.tryRows = min(e.h, (raceFirst+e.w-1)/e.w)
	} else {
		rc.start(rc.alive)
	}
	return rc, nil
}

// Tests: testSideBySide leaves out the trial, testRerun is called when a
// variant runs again.
var (
	testSideBySide bool
	testRerun      func(*frontend)
)

// start starts variants that are to run side by side.
func (rc *race) start(fs []*frontend) {
	for _, f := range fs {
		f.start()
	}
	rc.ownParses()
}

// ownParses gives every variant alive an optimal parse of its own, if they
// are fed at the same time.
func (rc *race) ownParses() {
	if !rc.par {
		return
	}
	next := []*optimal{rc.e.opt, rc.e.opt2}
	for _, f := range rc.alive {
		if f.tok.opt == nil {
			continue
		}
		f.tok.opt = nil
		if len(next) > 0 {
			f.tok.opt, next = next[0], next[1:]
		}
		if f.tok.opt == nil {
			f.tok.opt = newOptimal()
		}
	}
}

// try is the start of the race, up to the first comparison (or the end of the
// picture, if that comes first): the variants run one after the other over the
// same rows, instead of side by side, and one that has lost already gives its
// memory back before the next starts, so that there are seldom more than two in
// memory. It has lost when the comparison would drop it going by those that
// have run: the others can only make the best better. That holds if the
// comparison takes place at all, which it does not when one of them has coded
// too little (see compare): then all of them go on, and those that gave their
// memory back run again. The result is the same as side by side.
//
// With helpers two run at a time. That takes little more memory: the second
// is the one without the predictor, whose window is as large as those of two
// others, and which seldom stays.
func (rc *race) try() error {
	e := rc.e
	compare := rc.fed >= rc.next
	n := 1
	if rc.par {
		n = 2
	}
	for i := 0; i < len(rc.alive); i += n {
		ran := rc.alive[:min(i+n, len(rc.alive))]
		if err := rc.runTrial(ran[i:]); err != nil {
			return err
		}
		if !compare {
			continue
		}
		drop, _, ok := rc.losers(ran)
		if !ok {
			// It will not take place: none is dropped.
			compare = false
			for _, f := range ran {
				if f.parked {
					if testRerun != nil {
						testRerun(f)
					}
					if err := rc.runTrial([]*frontend{f}); err != nil {
						return err
					}
				}
			}
			continue
		}
		for k, f := range ran {
			if drop[k] && !f.parked {
				f.park()
			}
		}
	}
	e.mem.put(rc.rows)
	putAs(e.mem, rc.idxs)
	rc.rows, rc.idxs, rc.tryRows = nil, nil, 0
	if rc.fed >= rc.next {
		rc.compare()
	}
	rc.ownParses()
	return nil
}

// runTrial feeds the rows of the trial to the variants of fs, from the start,
// and finishes them if that is the whole picture and it is too small for a
// comparison.
func (rc *race) runTrial(fs []*frontend) error {
	for i, f := range fs {
		f.start()
		if i > 0 && f.tok.opt != nil {
			if rc.e.opt2 == nil {
				rc.e.opt2 = rc.e.mem.optimal()
			}
			f.tok.opt = rc.e.opt2
		}
	}
	w := rc.e.w
	whole := rc.nrows == rc.e.h && rc.fed < rc.next
	run := func(f *frontend) (err error) {
		for y := 0; y < rc.nrows && err == nil; y++ {
			if f.kind == kindIndex {
				err = f.feedIndex(rc.idxs[y*w : (y+1)*w])
			} else {
				err = f.feedRow(rc.rows[y*w : (y+1)*w])
			}
		}
		if err == nil && whole {
			err = f.end()
		}
		return err
	}
	if len(fs) == 1 {
		if err := run(fs[0]); err != nil {
			return err
		}
	} else {
		errs := rc.errs[:len(fs)]
		rc.e.env.Parallel(len(fs), func(i int) { errs[i] = run(fs[i]) })
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
	}
	if whole {
		for _, f := range fs {
			if err := f.finish(); err != nil {
				return err
			}
		}
	}
	return nil
}

// family reports whether two variants differ only in subtract green or in
// the predictors they try. A near-lossless variant is not of the family of
// a lossless one: which is smaller can change down the image (a smooth top
// where rounding saves nothing), so they are only dropped by dropRatio.
func family(a, b *frontend) bool {
	return a.kind == b.kind && a.pred == b.pred && a.ls.q == b.ls.q
}

func (rc *race) wantsARGB() bool {
	for _, f := range rc.alive {
		if f.kind != kindIndex {
			return true
		}
	}
	return false
}

// feed hands one image row to every variant still running: as pixels, and
// (for the variants that use a colour table) as indices.
func (rc *race) feed(row []uint32, idx []byte) error {
	if w := rc.e.w; rc.tryRows > 0 {
		if rc.rows == nil {
			rc.rows = rc.e.mem.get(rc.tryRows * w)
			if idx != nil {
				rc.idxs = getAs[uint8](rc.e.mem, rc.tryRows*w)
			}
		}
		copy(rc.rows[rc.nrows*w:], row)
		copy(rc.idxs[min(rc.nrows*w, len(rc.idxs)):], idx)
		rc.nrows++
		rc.fed += int64(w)
		if rc.nrows == rc.tryRows {
			return rc.try()
		}
		return nil
	}
	one := func(f *frontend) error {
		if f.kind == kindIndex {
			return f.feedIndex(idx)
		}
		return f.feedRow(row)
	}
	if rc.par && len(rc.alive) > 1 {
		errs := rc.errs[:len(rc.alive)]
		rc.e.env.Parallel(len(errs), func(i int) { errs[i] = one(rc.alive[i]) })
		for _, err := range errs {
			if err != nil {
				return err
			}
		}
	} else {
		for _, f := range rc.alive {
			if err := one(f); err != nil {
				return err
			}
		}
	}
	rc.fed += int64(rc.e.w)
	if len(rc.alive) > 1 && rc.fed >= rc.next {
		rc.compare()
	}
	return nil
}

// compare drops the variants that are too far behind the best.
func (rc *race) compare() {
	drop, again, ok := rc.losers(rc.alive)
	if again {
		return // try again after the next row
	}
	rc.next *= 2
	if !ok {
		return
	}
	keep := rc.alive[:0]
	for i, f := range rc.alive {
		if drop[i] {
			f.close()
		} else {
			keep = append(keep, f)
		}
	}
	rc.alive = keep
}

// losers projects the final size of every variant of fs from what it has
// coded so far and tells which are to be dropped. ok is false when it is too
// early to say: again when one is not far enough, or for what was coded.
func (rc *race) losers(fs []*frontend) (drop []bool, again, ok bool) {
	proj := make([]float64, len(fs))
	best, least := math.Inf(1), math.Inf(1)
	for i, f := range fs {
		at := f.standing()
		if at.done < raceFirst/8 {
			return nil, true, false
		}
		least = min(least, at.bits)
		proj[i] = at.bits * float64(f.total) / float64(at.done)
		best = min(best, proj[i])
	}
	if least < raceMinBits {
		// What was coded so far is too little to tell the variants apart
		// (the top of a picture that is mostly blank): judge later.
		return nil, false, false
	}
	// Of the variants of one family only the best goes on: what has been
	// coded is enough to tell them apart, and they all run the predictor
	// search, the expensive part.
	drop = make([]bool, len(fs))
	// Within a family, the cross-color transform has to be well ahead
	// to win: what is coded so far misjudges it (a photograph whose first
	// quarter it codes 2% smaller can come out 0.6% larger).
	fam := make([]float64, len(fs))
	for i, f := range fs {
		fam[i] = proj[i]
		if f.cross {
			fam[i] *= crossRaceMargin
		}
	}
	for i, f := range fs {
		ratio := rc.e.p.dropRatio
		if f.exact {
			// The lossless variant beside near-lossless ones goes on only
			// while it is the best: it is there for the images it wins by
			// far.
			ratio = 1
		}
		drop[i] = proj[i] > best*ratio
		for j, o := range fs {
			if j != i && family(f, o) && (fam[j] < fam[i] || fam[j] == fam[i] && j < i) {
				drop[i] = true
			}
		}
	}
	return drop, false, true
}
