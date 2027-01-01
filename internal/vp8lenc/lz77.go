package vp8lenc

import (
	"errors"
	"io"
	"math"
	"math/bits"
	"slices"
)

const (
	minMatch  = 3
	maxMatch  = 4096
	cacheMult = 0x1e35a7bd
)

// Token stream. Pass one writes what the LZ77 stage decided, pass two reads
// it back and turns it into bits once the prefix codes are known:
//
//	n (1..255), then n literal pixels (4 bytes each, or 1 byte holding green)
//	0, length-1 (2 bytes LE), distance in pixels (4 bytes LE)

// cacheCand simulates one colour-cache size during pass one so the best
// size can be picked afterwards.
type cacheCand struct {
	bits  uint
	shift uint
	tab   []uint32
	hit   []uint32 // hits per cache index
	// The channel histograms of the pixels that hit this cache and none of
	// the smaller ones: see stats.hits.
	hitCh [4][256]uint32
}

// stats collects the symbol histograms of a token stream.
type stats struct {
	lit       [4][256]uint32 // green, red, blue, alpha of every literal
	length    [numLength]uint32
	dist      [numDistance]uint32
	extraBits int64
	nLit      int64
	nCopy     int64
	cands     []cacheCand // from the smallest cache to the largest, their bits as far apart
	// The tables and the hits of all of them: entry k of the one of b bits is
	// at 1<<b + k, so that a pixel's entry in a cache of a bit less is at half
	// its place.
	tab, hit *[cacheHeap]uint32
	low      int  // the first entry of the smallest
	top      int  // and of the largest
	topShift uint // what a hash is shifted by for the largest
	step     uint // how many bits a cache has less than the next
}

// cacheHeap is the entries of caches of 1 to 10 bits.
const cacheHeap = 1 << 11

func newStats(cacheBits []uint) *stats {
	s := &stats{}
	if len(cacheBits) == 0 {
		return s
	}
	s.tab, s.hit = new([cacheHeap]uint32), new([cacheHeap]uint32)
	for _, b := range cacheBits {
		s.cands = append(s.cands, cacheCand{
			bits: b, shift: 32 - b,
			tab: s.tab[1<<b : 2<<b : 2<<b], hit: s.hit[1<<b : 2<<b : 2<<b],
		})
	}
	first, last := cacheBits[0], cacheBits[len(cacheBits)-1]
	s.low, s.top, s.topShift = 1<<first, 1<<last, 32-last
	s.step = 31 // past the only one
	if len(cacheBits) > 1 {
		s.step = cacheBits[1] - first
	}
	return s
}

// reset makes s as newStats returned it.
func (s *stats) reset() {
	n := *s
	*s = stats{cands: n.cands, tab: n.tab, hit: n.hit, low: n.low, top: n.top, topShift: n.topShift, step: n.step}
	if len(s.cands) > 0 {
		clear(s.tab[:])
		clear(s.hit[:])
	}
	for i := range s.cands {
		s.cands[i].hitCh = [4][256]uint32{}
	}
}

// hits is the channel histograms of the pixels that hit cache ci.
func (s *stats) hits(ci int) (sum [4][256]uint32) {
	for i := range s.cands[:ci+1] {
		for ch := range sum {
			for v, n := range s.cands[i].hitCh[ch] {
				sum[ch][v] += n
			}
		}
	}
	return sum
}

func (s *stats) addLit(p uint32) {
	s.nLit++
	s.lit[0][p>>8&0xff]++
	s.lit[1][p>>16&0xff]++
	s.lit[2][p&0xff]++
	s.lit[3][p>>24]++
	if len(s.cands) == 0 {
		return
	}
	// From the largest cache down: the last pixel of a smaller cache's entry
	// is the last of all those of the larger ones that make it up, so that a
	// pixel a cache does not have no smaller one has.
	k := int(p*cacheMult>>(s.topShift&31)) + s.top
	tab, step := s.tab, s.step&31
	if tab[k&(cacheHeap-1)] == p {
		hit, i := s.hit, len(s.cands)
		for ; k >= s.low && tab[k&(cacheHeap-1)] == p; k >>= step {
			hit[k&(cacheHeap-1)]++
			i--
		}
		c := &s.cands[i]
		c.hitCh[0][p>>8&0xff]++
		c.hitCh[1][p>>16&0xff]++
		c.hitCh[2][p&0xff]++
		c.hitCh[3][p>>24]++
	}
	for ; k >= s.low; k >>= step {
		tab[k&(cacheHeap-1)] = p
	}
}

// addCopy counts a copy of the given length; px are the pixels it leaves in
// the colour caches (all it copies, or the last of them that are different).
func (s *stats) addCopy(length int, dcode uint32, px []uint32) {
	s.nCopy++
	ls, ln, _ := prefixCode(uint32(length))
	ds, dn, _ := prefixCode(dcode)
	s.length[ls]++
	s.dist[ds]++
	s.extraBits += int64(ln + dn)
	// A pixel that repeats the one before it changes nothing: runs, which
	// is what most long copies are, go in once.
	var distinct [128]uint32
	for len(px) > 0 {
		n, last := 0, ^px[0]
		k := 0
		for ; k < len(px) && n < len(distinct); k++ {
			if p := px[k]; p != last {
				distinct[n], last = p, p
				n++
			}
		}
		px = px[k:]
		for i := range s.cands {
			c := &s.cands[i]
			tab, shift := c.tab, c.shift
			for _, p := range distinct[:n] {
				tab[p*cacheMult>>shift] = p
			}
		}
	}
}

// histSet is the five histograms of one Huffman group.
type histSet struct {
	green []uint32 // literals, length prefixes, cache indices
	red   []uint32
	blue  []uint32
	alpha []uint32
	dist  []uint32
}

// histograms returns the histograms for cache candidate ci (-1: no cache).
func (s *stats) histograms(ci int) *histSet {
	return s.histogramsIn(ci, make([]uint32, s.histWords(ci)))
}

// histWords is the length of the histograms for ci, one after the other.
func (s *stats) histWords(ci int) int {
	n := numLiteral + numLength + 3*256 + numDistance
	if ci >= 0 {
		n += 1 << s.cands[ci].bits
	}
	return n
}

// histogramsIn is histograms in w, which has room for them.
func (s *stats) histogramsIn(ci int, w []uint32) *histSet {
	w = w[:s.histWords(ci)]
	clear(w)
	g := len(w) - 3*256 - numDistance
	h := &histSet{green: w[:g:g], red: w[g:][:256:256], blue: w[g+256:][:256:256], alpha: w[g+512:][:256:256], dist: w[g+768:]}
	copy(h.green, s.lit[0][:])
	copy(h.red, s.lit[1][:])
	copy(h.blue, s.lit[2][:])
	copy(h.alpha, s.lit[3][:])
	copy(h.green[numLiteral:], s.length[:])
	copy(h.dist, s.dist[:])
	if ci >= 0 {
		hits := s.hits(ci)
		for v := 0; v < 256; v++ {
			h.green[v] -= hits[0][v]
			h.red[v] -= hits[1][v]
			h.blue[v] -= hits[2][v]
			h.alpha[v] -= hits[3][v]
		}
		copy(h.green[numLiteral+numLength:], s.cands[ci].hit)
	}
	return h
}

// estimate is roughly the number of bits the tokens counted so far will
// take, with the best of the colour caches being simulated.
func (s *stats) estimate() float64 {
	best := math.Inf(1)
	w := make([]uint32, s.histWords(len(s.cands)-1))
	for ci := -1; ci < len(s.cands); ci++ {
		var b float64
		for _, l := range s.histogramsIn(ci, w).lists() {
			b += entropy(l)
		}
		best = min(best, b)
	}
	return best + float64(s.extraBits)
}

// codeSet is the five prefix codes of one Huffman group.
type codeSet struct {
	c [5]*code // green, red, blue, alpha, distance
}

func (h *histSet) lists() [5][]uint32 {
	return [5][]uint32{h.green, h.red, h.blue, h.alpha, h.dist}
}

// bits is what build reports, without making the codes; lens is scratch,
// as long as the longest alphabet.
func (h *histSet) bits(lens []uint8) int64 {
	var bits int64
	for _, l := range h.lists() {
		bits += bestBits(l, lens[:len(l)])
	}
	return bits
}

// build makes the codes for h and returns them with the exact number of
// bits the trees and the symbols take (extra bits not included).
func (h *histSet) build() (*codeSet, int64) {
	cs := &codeSet{}
	var bits int64
	for i, l := range h.lists() {
		var b int64
		cs.c[i], b = bestCode(l)
		bits += b
	}
	return cs, bits
}

// costModel estimates what a symbol costs, in 1/16 bit, from the statistics
// gathered so far. It steers the LZ77 match decisions and the choice of
// predictor per block; it never affects correctness.
type costModel struct {
	lit    [4][256]uint16
	length [numLength]uint16
	dist   [numDistance]uint16
	hit    uint32 // a pixel found in the largest colour cache; 0 = unknown
	avg    uint32 // an average literal pixel
}

const costCap = 16 * 16

func (c *costModel) init() {
	for v := 0; v < 256; v++ {
		m := v
		if m > 128 {
			m = 256 - m
		}
		k := uint16(16 + float64(32*math.Log2(1+float64(m))))
		for ch := range c.lit {
			c.lit[ch][v] = min(k, costCap)
		}
	}
	for i := range c.length {
		c.length[i] = 16 * 6
	}
	for i := range c.dist {
		c.dist[i] = 16 * 7
	}
	c.avg = 16 * 8
}

// logHalfSmall holds log2(h+0.5) for the counts most symbols have.
var logHalfSmall = func() (t [1024]float64) {
	for h := range t {
		t[h] = math.Log2(float64(h) + 0.5)
	}
	return t
}()

func logHalf(h uint32) float64 {
	if h < uint32(len(logHalfSmall)) {
		return logHalfSmall[h]
	}
	return math.Log2(float64(h) + 0.5)
}

func fillCost(dst []uint16, hist []uint32, total float64) {
	if total <= 0 {
		return
	}
	lt := math.Log2(total + 1)
	for i, h := range hist {
		v := 16 * (lt - logHalf(h))
		dst[i] = uint16(max(0, min(v, costCap)))
	}
}

func (c *costModel) update(s *stats) {
	g := float64(s.nLit + s.nCopy)
	fillCost(c.lit[0][:], s.lit[0][:], g)
	for ch := 1; ch < 4; ch++ {
		fillCost(c.lit[ch][:], s.lit[ch][:], float64(s.nLit))
	}
	fillCost(c.length[:], s.length[:], g)
	fillCost(c.dist[:], s.dist[:], float64(s.nCopy))
	// The average literal: what a copy saves per pixel.
	avg := 16.0 * 8
	if s.nLit > 0 {
		avg = 0
		for ch := range c.lit {
			for v, h := range s.lit[ch] {
				avg += float64(float64(h) * float64(c.lit[ch][v]))
			}
		}
		avg /= float64(s.nLit)
	}
	c.hit = 0
	if n := len(s.cands); n > 0 && s.nLit > 0 {
		// A cache hit costs the share of hits among the green symbols plus
		// the spread of the hits over the cache indices.
		var hits float64
		for _, h := range s.cands[n-1].hit {
			hits += float64(h)
		}
		if hits >= 16 {
			v := 16 * (math.Log2((g+1)/hits) + entropy(s.cands[n-1].hit)/hits)
			c.hit = uint32(max(1, min(v, costCap)))
			// The share of literals the cache catches pays the hit price.
			if r := hits / float64(s.nLit); v < avg {
				avg = float64(r*v) + float64((1-r)*avg)
			}
		}
	}
	c.avg = uint32(max(avg, 1))
}

func (c *costModel) pixel(p uint32) uint32 {
	return uint32(c.lit[0][p>>8&0xff]) + uint32(c.lit[1][p>>16&0xff]) +
		uint32(c.lit[2][p&0xff]) + uint32(c.lit[3][p>>24])
}

// tokenizer is the LZ77 stage: it receives the transformed pixels in stream
// order, finds backward references with a hash chain over a sliding window
// of the most recent pixels, and writes tokens.
type tokenizer struct {
	width   int // pixels per row of the stream, for the 2-D distance codes
	buf     []uint32
	nbuf    int // the length buf grows to
	base    int // stream position of buf[0]
	n       int // pixels in buf
	cur     int // stream position of the next pixel to encode
	ins     int // stream position of the next pixel to put in the hash
	wsize   int
	wmask   int
	maxDist int
	head    []uint32 // hash -> position+1 of the latest pixel with it
	prev    []uint32 // position&wmask -> position+1 of the previous one
	nprev   int      // the length prev grows to
	mem     *store   // where head, prev and buf are from
	hshift  uint
	chain   int
	// Of the searches since the last reckoning (idle): how many, and what
	// their copies saved (1/16 bit); rest is the pixels still to be coded
	// without a search.
	searched, rest int
	saved16        int64
	nice           int
	lazy           bool
	lit1           bool
	st             *stats
	cm             costModel
	nextCM         int64
	out            io.Writer
	obuf           []byte
	run            int // index in obuf of the open literal run's count, or -1
	err            error
	opt            *optimal // the optimal parse, if used
	weigh          bool     // the optimal parse weighs literals and hits as libwebp does
	ends           []matchEnd
	// The run of equal pixels the last search was in: it started at
	// stream position runFrom, and the search was at runAt-1 (0: none).
	runAt, runFrom int
	rle            bool // matches only at distance 1 and a row up, greedily (processRLE)
	// box lists the distances to the nearest pixels above and to the left
	// whose codes are the cheapest (but 1 and width), cheapest first.
	box []int
	// boxOff is box for boxSIMD: how far from a pixel they are (the rest 0),
	// and boxFar the furthest; 0 when box does not fit.
	boxOff [16]int32
	boxFar int
	// With par, the optimal parse enters a whole stretch into the hash
	// chains first and searches its pixels on several cores, each part by
	// one of searchers: a copy of the tokenizer with matchEnds of its own.
	// Each search starts from the chain link of its own pixel (ahead),
	// which is where the head of its hash was before the pixel went in,
	// and the links the stretch overwrote, of the pixels a window before
	// it, are read from saved (from saveFrom on, see link): the candidates,
	// and the matches, are those of searching one pixel after the other.
	par       func(n int, fn func(int))
	ahead     bool
	searchers []*tokenizer
	saved     []uint32
	saveFrom  int
	emask     int // matchEnds-1, or less in a searcher
}

// link is the chain link of position c: the position+1 before it with the
// same hash.
func (t *tokenizer) link(c int) int {
	if t.ahead {
		if k := c - t.saveFrom; uint(k) < uint(len(t.saved)) {
			return int(t.saved[k])
		}
	}
	return int(t.prev[c&t.wmask])
}

// matchEnd remembers where the match at a distance ends: a match at
// distance d that ends at position e (the first pixel that differs from
// the one d before it) ends there whichever position before e it starts
// from. So a search going on through the same long repeat, as one at every
// pixel does (the optimal parse, see optimal.go), finds the lengths again
// without comparing the pixels again. exact is false when the end was not
// seen, the comparison having stopped at its limit: e is then where it is
// known to go on to at least.
type matchEnd struct {
	d, e  int32
	exact bool
}

// matchEnds is the number of distances remembered, a power of two.
const (
	matchEnds     = 4096
	matchEndBytes = matchEnds * 12
)

const tokenFlush = 32 << 10

// Where the pixels do not repeat (an alpha plane that is a photograph, noise)
// the searches find short copies that save next to nothing, at most of the
// cost of coding the plane. After every idleSearches searches the tokenizer
// reckons what their copies saved: if that is less than 1/idleShare of what
// the pixels cost as literals, the next idleRest pixels are coded as
// literals without a search, unless a run of idleRun equal pixels begins.
// Then it searches again, so that a part of the image that does repeat is
// found within idleRest pixels of where it begins. (The fast parse only:
// the optimal parse is asked for to get the last few percent.)
const (
	idleSearches = 4096
	idleShare    = 64
	idleRest     = 16 * idleSearches
	idleRun      = 8
)

// idle is the reckoning after idleSearches searches.
func (t *tokenizer) idle() {
	if t.searched < idleSearches {
		return
	}
	if t.saved16*idleShare < int64(t.searched)*int64(t.cm.avg) {
		t.rest = idleRest
	}
	t.searched, t.saved16 = 0, 0
}

// equalRun reports whether the pixels of px are all the same.
func equalRun(px []uint32) bool {
	for _, p := range px[1:] {
		if p != px[0] {
			return false
		}
	}
	return true
}

// tokenizerSizes gives the sizes, in elements, of the pixel buffer, the hash
// heads and the chain links of a tokenizer for `total` pixels.
func tokenizerSizes(total int64, window int) (nbuf, nhead, nprev int) {
	look := max(2*(maxMatch+4), window/4)
	nbuf = int(min(total, int64(window+look)))
	hb := 12
	for 1<<hb < window && hb < 17 {
		hb++
	}
	return nbuf, 1 << hb, int(min(total, int64(window)))
}

// tokenizerStart is how many pixels the buffer and the chain links of a
// tokenizer have room for at first: those of the trial of the variants
// (race.try), at the end of which most of them are dropped. Only the windows
// of the variants without the predictor are larger. (Tests change it.)
var tokenizerStart = raceFirst + maxDim

// tokenizerWords is what newTokenizer gets from the store, in elements.
func tokenizerWords(total int64, window int) int {
	nbuf, nhead, nprev := tokenizerSizes(total, window)
	return min(nbuf, tokenizerStart) + nhead + min(nprev, tokenizerStart) + wordsOf[uint8](tokenFlush+1024) + wordsOf[matchEnd](matchEnds)
}

// newTokenizer builds a tokenizer whose window is `window` pixels (a power
// of two). If buf is not nil it already holds the whole stream.
func newTokenizer(width int, total int64, window int, buf []uint32, out io.Writer, st *stats, mem *store) *tokenizer {
	nbuf, nhead, nprev := tokenizerSizes(total, window)
	t := &tokenizer{
		width: width, wsize: window, wmask: window - 1, emask: matchEnds - 1,
		maxDist: min(window-1, maxDistance),
		head:    mem.get(nhead),
		prev:    mem.get(min(nprev, tokenizerStart)),
		nprev:   nprev, mem: mem,
		st: st, out: out, run: -1,
		chain: 32, nice: 256, lazy: true,
		nextCM: 256,
	}
	for 1<<(32-t.hshift) != nhead {
		t.hshift++
	}
	if buf != nil {
		t.buf, t.nbuf, t.n = buf, len(buf), len(buf)
	} else {
		t.buf, t.nbuf = mem.get(min(nbuf, tokenizerStart)), nbuf
	}
	t.obuf = getAs[uint8](mem, tokenFlush+1024)[:0]
	t.ends = getAs[matchEnd](mem, matchEnds)
	t.cm.init()
	return t
}

// matchAt is the length, up to limit, of the match of the pixels at p
// (an index in buf) with those d before them.
func (t *tokenizer) matchAt(p, d, limit int) int {
	pos := p + t.base
	m := &t.ends[d&t.emask]
	k := 0
	if int(m.d) == d && int(m.e) > pos {
		k = int(m.e) - pos
		if m.exact || k >= limit {
			return min(k, limit)
		}
	}
	l := k + matchLen(t.buf, p-d+k, p+k, limit-k)
	m.d, m.e, m.exact = int32(d), int32(pos+l), l < limit
	return l
}

func (t *tokenizer) hash(p int) uint32 {
	b := t.buf[p : p+3 : p+3]
	return ((b[0]*0x9e3779b1+b[1])*0x85ebca6b + b[2]) * 0xc2b2ae35 >> t.hshift
}

// free gives the buffers back.
func (t *tokenizer) free() {
	t.mem.put(t.head, t.prev, t.buf, t.saved)
	putAs(t.mem, t.obuf)
	putAs(t.mem, t.ends)
	for _, s := range t.searchers {
		putAs(t.mem, s.ends)
	}
	t.head, t.prev, t.buf, t.obuf, t.ends, t.opt = nil, nil, nil, nil, nil, nil
	t.searchers, t.saved, t.par = nil, nil, nil
}

// insertTo enters every position before pos into the hash chains.
func (t *tokenizer) insertTo(pos int) {
	if pos > len(t.prev) && len(t.prev) < t.nprev {
		t.prev = t.mem.grow(t.prev, t.nprev) // not yet used a second time round
	}
	end := t.base + t.n - 2
	for ; t.ins < pos; t.ins++ {
		if t.ins >= end {
			continue
		}
		h := t.hash(t.ins - t.base)
		t.prev[t.ins&t.wmask] = t.head[h]
		t.head[h] = uint32(t.ins + 1)
	}
}

func matchLen(buf []uint32, a, b, limit int) int {
	x, y := buf[a:a+limit], buf[b:b+limit]
	if useSIMD && limit >= 12 {
		for i, v := range y[:4] {
			if x[i] != v {
				return i
			}
		}
		n := (limit - 4) &^ 7
		k := 4 + matchSIMD(&x[4], &y[4], n)
		if k < 4+n {
			return k
		}
		for ; k < limit && x[k] == y[k]; k++ {
		}
		return k
	}
	for i := range x {
		if x[i] != y[i] {
			return i
		}
	}
	return limit
}

// matchCost is what coding a copy of the given length and distance costs,
// in 1/16 bit.
func (t *tokenizer) matchCost(length, dist int) int32 {
	ls, ln, _ := prefixCode(uint32(length))
	ds, dn, _ := prefixCode(distCode(dist, t.width))
	return int32(t.cm.length[ls]) + int32(t.cm.dist[ds]) + 16*int32(ln+dn)
}

// find looks for the best match for the pixels at pos: the one that saves
// the most bits over literals, going by the average cost of a literal.
// Distances are far from equally expensive (a pixel in the row above costs
// a few bits, one 100000 pixels back about twenty), so the longest match is
// not always the best. value is the estimated saving in 1/16 bit.
func (t *tokenizer) find(pos int) (bestLen, bestDist int, value int32) {
	buf := t.buf
	p := pos - t.base
	limit := min(maxMatch, t.n-p)
	if limit < minMatch {
		return 0, 0, 0
	}
	avg := int32(t.cm.avg)
	value = math.MinInt32
	run := 0 // the length of the match at distance 1
	if p >= 1 && buf[p-1] == buf[p] {
		run = t.matchAt(p, 1, limit)
		bestLen, bestDist = run, 1
		value = int32(bestLen)*avg - t.matchCost(bestLen, 1)
	}
	if w := t.width; w > 1 && p >= w && w <= t.maxDist && buf[p-w] == buf[p] && bestLen < limit {
		l := t.matchAt(p, w, limit)
		if v := int32(l)*avg - t.matchCost(l, w); v > value {
			bestLen, bestDist, value = l, w, v
		}
	}
	if bestLen >= t.nice || bestLen == limit || limit < minMatch {
		return
	}
	lowest := max(pos-t.maxDist, t.base)
	var cand int
	if t.ahead {
		cand = int(t.prev[pos&t.wmask])
	} else {
		cand = int(t.head[t.hash(p)])
	}
	chain := t.chain
	if run >= 3 {
		// Inside a run of equal pixels, the latest candidates are the
		// run's own pixels behind p: their matches end where the run
		// does, as the one at distance 1, at longer distances.
		// The search passes over them, to the pixels before the run (the
		// candidates of the chain that follow the run's first pixel, which
		// has the same hash as p).
		from := max(t.runStart(pos, lowest), lowest)
		if pos-from >= chain || from == lowest {
			return
		}
		chain -= pos - from
		cand = t.link(from)
	}
	for ; cand > 0 && chain > 0; chain-- {
		c := cand - 1
		if c < lowest {
			break
		}
		q := c - t.base
		// Only candidates at least as long as the best so far are measured:
		// those whose first pixel and last few of that length are the same
		// (where pixels change slowly, an alpha plane's soft edge, most of
		// a chain's candidates begin alike and are shorter; a candidate for
		// the least length has its three pixels alike by its hash).
		if buf[q] == buf[p] && (bestLen <= minMatch || tailEqual(buf, q, p, bestLen)) {
			if l := t.matchAt(p, pos-c, limit); l >= bestLen && l >= minMatch {
				if v := int32(l)*avg - t.matchCost(l, pos-c); v > value {
					bestLen, bestDist, value = l, pos-c, v
					if l >= t.nice || l == limit {
						break
					}
				}
			}
		}
		next := t.link(c)
		if next >= cand {
			break
		}
		cand = next
	}
	return
}

// tailEqual reports whether the last pixels of the n from q and of the n
// from p are the same: up to six of them, the first not among them.
func tailEqual(buf []uint32, q, p, n int) bool {
	a, b := buf[q:q+n], buf[p:p+n]
	for k := n - 1; k > 0 && k >= n-6; k-- {
		if a[k] != b[k] {
			return false
		}
	}
	return true
}

// boxMatch is the longest match at one of the distances of box, the
// cheapest of those as long.
func (t *tokenizer) boxMatch(pos int) (bestLen, bestDist int) {
	buf := t.buf
	p := pos - t.base
	limit := min(maxMatch, t.n-p)
	if limit < minMatch {
		return 0, 0
	}
	if useSIMD && t.boxFar != 0 && t.boxFar <= min(p, t.maxDist) {
		// Those where the first pixel is the same: most often none.
		for set := boxSIMD(&buf[p], &t.boxOff) & (1<<len(t.box) - 1); set != 0; set &= set - 1 {
			d := t.box[bits.TrailingZeros32(set)]
			if chk := max(bestLen, 1) - 1; buf[p-d+chk] == buf[p+chk] {
				if l := t.matchAt(p, d, limit); l > bestLen {
					bestLen, bestDist = l, d
					if l == limit {
						break
					}
				}
			}
		}
		if bestLen < minMatch {
			return 0, 0
		}
		return
	}
	for _, d := range t.box {
		if d > p || d > t.maxDist {
			continue
		}
		q := p - d
		if chk := max(bestLen, 1) - 1; buf[q+chk] == buf[p+chk] && buf[q] == buf[p] {
			if l := t.matchAt(p, d, limit); l > bestLen {
				bestLen, bestDist = l, d
				if l == limit {
					break
				}
			}
		}
	}
	if bestLen < minMatch {
		return 0, 0
	}
	return
}

// setBox has the matches at the distances of box looked for as well.
func (t *tokenizer) setBox(box []int) {
	t.box, t.boxFar = box, 0
	if len(box) == 0 || len(box) > len(t.boxOff) || slices.Min(box) < 1 || slices.Max(box) > math.MaxInt32/2 {
		return
	}
	for i, d := range box {
		t.boxOff[i] = int32(-d)
	}
	t.boxFar = slices.Max(box)
}

// boxDistances lists the distances whose codes are 3 to k, cheapest code
// first (codes 1 and 2 are width and 1, which find always tries).
func boxDistances(width, k int) []int {
	byCode := make([]int, k+1)
	for y := 0; y < 8; y++ {
		for x := -8; x <= 8; x++ {
			d := y*width + x
			if d <= 1 || d == width {
				continue
			}
			if c := int(distCode(d, width)); c <= k && byCode[c] == 0 {
				byCode[c] = d
			}
		}
	}
	var out []int
	for _, d := range byCode {
		if d != 0 {
			out = append(out, d)
		}
	}
	return out
}

// runStart is where the run of equal pixels that pos is in (buf[p-1] ==
// buf[p]) starts, or a later position: the search looks no further back
// than lowest, nor further than the hash chain goes.
func (t *tokenizer) runStart(pos, lowest int) int {
	if t.runAt == pos {
		// The last search was at pos-1, in the same run.
		t.runAt = pos + 1
		return t.runFrom
	}
	buf, p := t.buf, pos-t.base
	q := p - 1
	for stop := max(lowest-t.base, p-t.chain); q > stop && buf[q-1] == buf[p]; q-- {
	}
	t.runAt, t.runFrom = pos+1, q+t.base
	return t.runFrom
}

// worth reports whether coding the match costs less than the literals it
// replaces, this time going by the cost of those very pixels.
func (t *tokenizer) worth(pos, length, dist int) bool {
	if length < minMatch {
		return false
	}
	if length >= 64 {
		return true
	}
	cc := uint32(t.matchCost(length, dist))
	var lc uint32
	p := pos - t.base
	if hit := t.cm.hit; hit != 0 {
		// Literals the colour cache is likely to catch are cheap.
		cache := &t.st.cands[len(t.st.cands)-1]
		for _, px := range t.buf[p : p+length] {
			c := t.cm.pixel(px)
			if c > hit && cache.tab[px*cacheMult>>cache.shift] == px {
				c = hit
			}
			if lc += c; lc > cc {
				return true
			}
		}
		return false
	}
	for _, px := range t.buf[p : p+length] {
		if lc += t.cm.pixel(px); lc > cc {
			return true
		}
	}
	return false
}

func (t *tokenizer) flushOut() {
	if t.err == nil && len(t.obuf) > 0 {
		_, t.err = t.out.Write(t.obuf)
	}
	t.obuf = t.obuf[:0]
	t.run = -1
}

func (t *tokenizer) literal(pos int) {
	p := t.buf[pos-t.base]
	t.st.addLit(p)
	if t.run < 0 || t.obuf[t.run] == 255 {
		if len(t.obuf) >= tokenFlush {
			t.flushOut()
		}
		t.run = len(t.obuf)
		t.obuf = append(t.obuf, 0)
	}
	t.obuf[t.run]++
	if t.lit1 {
		t.obuf = append(t.obuf, byte(p>>8))
	} else {
		t.obuf = append(t.obuf, byte(p), byte(p>>8), byte(p>>16), byte(p>>24))
	}
}

func (t *tokenizer) copyRef(pos, length, dist int) {
	p := pos - t.base
	px := t.buf[p : p+length]
	if dist < length {
		// The copy repeats its last dist pixels: entering those leaves the
		// colour caches as entering all of them does.
		px = px[length-dist:]
	}
	t.st.addCopy(length, distCode(dist, t.width), px)
	if len(t.obuf) >= tokenFlush {
		t.flushOut()
	}
	t.run = -1
	l := length - 1
	t.obuf = append(t.obuf, 0, byte(l), byte(l>>8), byte(dist), byte(dist>>8), byte(dist>>16), byte(dist>>24))
}

// process encodes the buffered pixels. Unless final, it stops short of the
// end so that every match search sees a full look-ahead.
func (t *tokenizer) process(final bool) {
	if t.rle {
		t.processRLE(final)
		return
	}
	if t.opt != nil {
		t.processOptimal(final)
		return
	}
	end := t.base + t.n
	stop := end
	if !final {
		stop -= maxMatch + 2
	}
	for t.cur < stop {
		if n := t.st.nLit + t.st.nCopy; n >= t.nextCM {
			t.cm.update(t.st)
			if t.nextCM < 1<<18 {
				t.nextCM *= 4
			} else {
				t.nextCM += 1 << 18
			}
		}
		pos := t.cur
		if t.rest > 0 {
			// Copies have not paid lately (see idle): literals, until a run
			// of equal pixels begins or the rest is over.
			if p := pos - t.base; p < 1 || p+idleRun > t.n || !equalRun(t.buf[p-1:p+idleRun]) {
				t.literal(pos)
				t.insertTo(pos + 1)
				t.cur = pos + 1
				t.rest--
				continue
			}
			t.rest = 0
		}
		l, d, v := t.find(pos)
		t.searched++
		if !t.worth(pos, l, d) {
			t.literal(pos)
			t.insertTo(pos + 1)
			t.cur = pos + 1
			t.idle()
			continue
		}
		if t.lazy {
			// Take a match starting one pixel later if it saves more.
			for l < t.nice && pos+1 < stop {
				t.insertTo(pos + 1)
				l2, d2, v2 := t.find(pos + 1)
				if v2 <= v || !t.worth(pos+1, l2, d2) {
					break
				}
				t.literal(pos)
				pos++
				l, d, v = l2, d2, v2
			}
		}
		t.copyRef(pos, l, d)
		t.insertTo(pos + l)
		t.cur = pos + l
		t.saved16 += int64(v)
		t.idle()
	}
}

// push appends pixels to the stream.
func (t *tokenizer) push(px []uint32) error {
	// (Also when it would be just full: a full buffer means to processOptimal
	// that the window has to move.)
	if t.n+len(px) >= len(t.buf) && len(t.buf) < t.nbuf {
		t.buf = t.mem.grow(t.buf, t.nbuf)
	}
	for len(px) > 0 {
		if t.n == len(t.buf) {
			// Slide: keep the window behind cur and whatever is not encoded.
			shift := t.cur - t.wsize - t.base
			if shift <= 0 {
				return errors.New("goimgtools: vp8l: window stalled")
			}
			copy(t.buf, t.buf[shift:t.n])
			t.n -= shift
			t.base += shift
		}
		k := copy(t.buf[t.n:], px)
		t.n += k
		px = px[k:]
		t.process(false)
		if t.err != nil {
			return t.err
		}
	}
	return nil
}

// finish encodes what is left and flushes the tokens.
func (t *tokenizer) finish() error {
	t.process(true)
	t.flushOut()
	return t.err
}

// processRLE is process with matches only at distance 1 (runs) and one row
// up, taken greedily: the longer of the two, the run on a tie, if 4 pixels
// or more long, else a literal (libwebp's BackwardReferencesRle,
// src/enc/backward_references_enc.c).
func (t *tokenizer) processRLE(final bool) {
	end := t.base + t.n
	stop := end
	if !final {
		stop -= maxMatch + 2
	}
	for t.cur < stop {
		pos := t.cur
		p := pos - t.base
		limit := min(maxMatch, t.n-p)
		run, up := 0, 0
		if p >= 1 {
			run = t.matchAt(p, 1, limit)
		}
		if w := t.width; p >= w && w <= t.maxDist {
			up = t.matchAt(p, w, limit)
		}
		switch {
		case run >= up && run >= rleMin:
			t.copyRef(pos, run, 1)
			t.cur += run
		case up >= rleMin:
			t.copyRef(pos, up, t.width)
			t.cur += up
		default:
			t.literal(pos)
			t.cur++
		}
	}
}

// rleMin is the shortest copy processRLE takes.
const rleMin = 4
