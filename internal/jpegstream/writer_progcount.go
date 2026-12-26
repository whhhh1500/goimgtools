package jpegstream

import mbits "math/bits"

// scanCounter counts the symbols of scans, one MCU row after the other.
type scanCounter interface {
	mcuRow(st *progStore, m int)
	finish()
}

// maxCuts is the most places a bandCounter cuts at.
const maxCuts = len(freqSplits)

// bandCounter counts, in one pass over a component's blocks, the first
// scans of its coefficients 1 to 63 without their low al bits: of all of
// them, and of the two bands on either side of each of some cuts. The scans
// have most symbols in common. A symbol is a coefficient that is not zero
// with the run of zeros before it: those of the band below a cut are the
// same as without the cut, and so are those above, but for the first, whose
// run starts at the cut. The symbols are counted by the part between two
// cuts they are in, and for each cut what differs. Only the runs of blocks
// that end early (EOB) are kept for each scan.
type bandCounter struct {
	comp int
	al   uint
	cuts []int // ascending: the last coefficient of the band below
	// The scans counted, which get their statistics from finish.
	all    *progScan   // all of the coefficients
	lo, hi []*progScan // below and above each cut

	base  [64]uint16                 // of each coefficient, its part's counts in hist
	hist  [(maxCuts + 1) * 256]int64 // the symbols of each part
	extra [maxCuts + 1]int64         // and their bits besides the codes
	blank int                        // blocks of zeros not yet added to the runs
	ends  [1 + 2*maxCuts]bandEnds    // all, then below and above each cut
	diff  [maxCuts]*[256]int64       // above each cut, the difference of the first symbols
}

// bandEnds counts the EOB runs of a scan.
type bandEnds struct {
	run int
	n   [15]int64 // by the bits of their length after the first
}

// maxEOBRun is the longest EOB run.
const maxEOBRun = 0x7fff

func (e *bandEnds) flush() {
	if e.run != 0 {
		e.n[mbits.Len32(uint32(e.run))-1]++
		e.run = 0
	}
}

// add adds n blocks to the run.
func (e *bandEnds) add(n int) {
	e.run += n
	for e.run >= maxEOBRun {
		e.n[14]++
		e.run -= maxEOBRun
	}
}

// newBandCounter makes the scans of component comp at al: all of 1 to 63,
// and the bands of each cut.
func newBandCounter(e *encoder, comp, al int, cuts ...int) *bandCounter {
	c := &bandCounter{comp: comp, al: uint(al), cuts: cuts}
	scan := func(ss, se int) *progScan {
		return &progScan{e: e, gather: true, comps: []int{comp}, ss: ss, se: se, al: al}
	}
	c.all = scan(1, 63)
	part := 0
	for k := range c.base {
		if part < len(cuts) && k > cuts[part] {
			part++
		}
		c.base[k] = uint16(part * 256)
	}
	for i, s := range cuts {
		c.lo, c.hi = append(c.lo, scan(1, s)), append(c.hi, scan(s+1, 63))
		c.diff[i] = new([256]int64)
	}
	return c
}

func (c *bandCounter) mcuRow(st *progStore, m int) {
	b := &st.comp[c.comp]
	for r := 0; r < b.v && m*b.v+r < b.bh; r++ {
		for i := r * b.stride; i < r*b.stride+b.bw; i++ {
			o := i * blockBytes
			c.block(b.buf[o:o+blockBytes:o+blockBytes], int(b.last[i]))
		}
	}
}

// block counts the block w, whose last coefficient that is not zero is last.
func (c *bandCounter) block(w []byte, last int) {
	m := acMarks(w, 1, last, c.al)
	if m == 0 {
		c.blank++
		return
	}
	if c.blank != 0 {
		c.addBlank()
	}
	k := 1
	for b := m; b != 0; b &= b - 1 {
		j := mbits.TrailingZeros64(b) & 63
		n := acSize(w, j, c.al)
		base := int(c.base[j])
		r := j - k
		if r > 15 {
			c.hist[base+0xf0] += int64(r >> 4)
			r &= 15
		}
		c.hist[base+r<<4+n]++
		c.extra[base>>8] += int64(n)
		k = j + 1
	}
	c.ends[0].flush()
	if k <= 63 {
		c.ends[0].run = 1
	}
	for i, s := range c.cuts {
		lo, hi := &c.ends[1+2*i], &c.ends[2+2*i]
		below := m & (2<<uint(s&63) - 1)
		above := m ^ below
		atCut := m >> uint(s&63) & 1
		if below == 0 {
			lo.add(1)
		} else {
			lo.flush()
			lo.run = int(1 - atCut)
		}
		if above == 0 {
			hi.add(1)
			continue
		}
		hi.flush()
		hi.run = int(1 - m>>63)
		if atCut == 0 {
			// The first symbol above: its run starts at the cut.
			j := mbits.TrailingZeros64(above)
			n := acSize(w, j, c.al)
			prev := max(mbits.Len64(below)-1, 0)
			was, is := j-prev-1, j-s-1
			d := c.diff[i]
			d[0xf0] += int64(is>>4 - was>>4)
			d[uint8(was<<4|n)]--
			d[uint8(is<<4|n)]++
		}
	}
}

func (c *bandCounter) addBlank() {
	for i := range c.ends[:1+2*len(c.cuts)] {
		c.ends[i].add(c.blank)
	}
	c.blank = 0
}

// finish gives the scans their statistics.
func (c *bandCounter) finish() {
	if c.blank != 0 {
		c.addBlank()
	}
	t := min(c.comp, 1)
	give := func(s *progScan, end *bandEnds, from, to int, diff *[256]int64) {
		end.flush()
		f := &s.freq[t]
		for p := from; p < to; p++ {
			for v, n := range c.hist[p*256 : (p+1)*256] {
				f[v] += n
			}
			s.extra += c.extra[p]
		}
		for v, n := range end.n {
			f[v<<4] += n
			s.extra += int64(v) * n
		}
		if diff != nil {
			for v, n := range diff {
				f[v] += n
			}
		}
	}
	give(c.all, &c.ends[0], 0, len(c.cuts)+1, nil)
	for i := range c.cuts {
		give(c.lo[i], &c.ends[1+2*i], 0, i+1, nil)
		give(c.hi[i], &c.ends[2+2*i], i+1, len(c.cuts)+1, c.diff[i])
	}
}

// acMarks marks the coefficients of w that are not zero without their low
// al bits, from ss to end.
func acMarks(w []byte, ss, end int, al uint) uint64 {
	if end < ss {
		return 0
	}
	if acMaskSIMD {
		return acMaskAsm(&w[0], al) & (^uint64(0) >> uint(63-end)) &^ (1<<uint(ss) - 1)
	}
	var m uint64
	for k := ss; k <= end; k++ {
		v := coefAt(w, k)
		a := uint32((v^v>>31)-v>>31) >> al
		m |= uint64((a|-a)>>31) << uint(k)
	}
	return m
}

// acSize is the number of bits of coefficient k of w without its low al.
func acSize(w []byte, k int, al uint) int {
	v := coefAt(w, k)
	return mbits.Len32(uint32((v^v>>31)-v>>31) >> (al & 31))
}
