package ops

import "encoding/binary"

// CLAHE over a strip by histograms of columns: the window's histogram is
// moved a pixel along by adding the histogram of the column that comes in
// and taking off that of the one that leaves, 256 counts at once instead of
// a row at a time, so that the time does not grow with the window. The
// histograms of all columns would take 1.5KB each and be out of the cache
// at every pixel: a strip is made in blocks of columns instead, a block's
// histograms moved down the strip row by row.
//
// Counts are 16 bits, four to a word (level v in bits 16*(v%4) on of word
// v/4), 64 words to a channel, the channels of a column one after another.

const (
	claheWords  = 3 * 64
	claheBlock  = 340       // columns whose histograms are held, at most (510KB)
	claheMaxWin = 1<<15 - 1 // pixels of a window whose counts are sure to fit
)

type claheStrip struct {
	w, width, height, slope int
	offs                    []int // byte offset of column x-width/2-1, x from 0
	div                     uint64
	parts                   []clahePart
}

// clahePart is the scratch of a part of the work.
type clahePart struct {
	cols []uint64
	hist [claheWords]uint64
	res  []uint16 // of each pixel's channels: the counts kept, and those to its level
}

// claheColumns reports whether the window is one these histograms do, and
// do sooner than claheRow.
func claheColumns(width, height int) bool {
	if width*height > claheMaxWin || width > claheBlock/2 {
		return false
	}
	return useWindowSIMD && height >= 4 || height >= 24
}

func newClaheStrip(w, width, height, slope int) *claheStrip {
	c := &claheStrip{w: w, width: width, height: height, slope: min(slope, claheMaxWin)}
	c.offs = make([]int, w+width)
	for x := range c.offs {
		c.offs[x] = 4 * mirrorIndex(x-width/2-1, w)
	}
	// 255*s/n for s to n, as a product: exact while 255*n*n < 2^40.
	n := uint64(width * height)
	c.div = 1<<40/n + 1
	return c
}

// block is how many pixels of a row are made at a time.
func (c *claheStrip) block() int { return min(4*c.width, claheBlock-c.width, c.w) }

func (c *claheStrip) partSize() int64 {
	return int64(c.block()+c.width)*claheWords*8 + claheWords*8 + int64(c.block())*6*2
}

func (c *claheStrip) init(parts int) {
	c.parts = make([]clahePart, parts)
	for i := range c.parts {
		c.parts[i].cols = make([]uint64, (c.block()+c.width)*claheWords)
		c.parts[i].res = make([]uint16, 6*c.block())
	}
}

// count adds d (1, or -1 as the word it wraps to) to the levels of pixel v
// in the histograms of a column.
func claheCount(h *[claheWords]uint64, v uint32, d uint64) {
	h[v>>2&63] += d << (v & 3 * 16)
	h[64+v>>10&63] += d << (v >> 8 & 3 * 16)
	h[128+v>>18&63] += d << (v >> 16 & 3 * 16)
}

// rows makes columns x0 to x1-1 of rows y0 to y1-1 into out (whose first
// row is y0's) with part p; row gives a row of the source by its number,
// which may be past the edges.
func (c *claheStrip) rows(p *clahePart, x0, x1, y0, y1 int, row func(y int) []uint8, out []uint8, stride int) {
	top := y0 - c.height/2
	n := uint64(c.width * c.height)
	for ; x0 < x1; x0 += c.block() {
		m := min(c.block(), x1-x0) // pixels
		offs := c.offs[x0 : x0+m+c.width]
		cols := p.cols[:(m+c.width)*claheWords]
		// Column j of the block is column x0-width/2-1+j of the picture:
		// j leaves the window as pixel j comes, j+width enters.
		clear(cols)
		for y := top; y < top+c.height; y++ {
			r := row(y)
			for j, o := range offs {
				claheCount((*[claheWords]uint64)(cols[j*claheWords:]), binary.LittleEndian.Uint32(r[o:]), 1)
			}
		}
		for y := y0; y < y1; y++ {
			if y > y0 {
				gone, in := row(y-1-c.height/2), row(y-1-c.height/2+c.height)
				for j, o := range offs {
					h := (*[claheWords]uint64)(cols[j*claheWords:])
					claheCount(h, binary.LittleEndian.Uint32(gone[o:]), ^uint64(0))
					claheCount(h, binary.LittleEndian.Uint32(in[o:]), 1)
				}
			}
			src := row(y)[4*x0:][:4*m]
			claheRun(p, cols, c.width, src, uint16(c.slope))
			d := out[(y-y0)*stride+4*x0:][:4*m]
			for i := 0; i < m; i++ {
				q, s, e := p.res[6*i:6*i+6:6*i+6], src[4*i:4*i+4:4*i+4], d[4*i:4*i+4:4*i+4]
				e[0] = c.level(q[0], q[1], s[0], n)
				e[1] = c.level(q[2], q[3], s[1], n)
				e[2] = c.level(q[4], q[5], s[2], n)
				e[3] = s[3]
			}
		}
	}
}

// level is claheHist.level from the counts kept and those to level t.
func (c *claheStrip) level(kept, sum uint16, t uint8, n uint64) uint8 {
	over := uint32(n) - uint32(kept)
	return uint8(uint64(255*(uint32(sum)+(uint32(t)+1)*over/256)) * c.div >> 40)
}

// claheRamp is 256 lanes of ones and 256 of zeros: from 255-t on, the lanes
// of the levels to t.
var claheRamp = func() (r [512]uint16) {
	for i := range 256 {
		r[i] = 0xffff
	}
	return
}()

// claheRun moves the window over the len(src)/4 pixels of src and puts in
// p.res, for each of their three channels, the sum of the counts cut at lim
// and that of the levels to the pixel's.
func claheRun(p *clahePart, cols []uint64, width int, src []uint8, lim uint16) {
	n := len(src) / 4
	clear(p.hist[:])
	if useWindowSIMD {
		_, _ = cols[(n+width)*claheWords-1], p.res[6*n-1]
		claheSumSIMD(&p.hist[0], &cols[0], width)
		claheRunSIMD(&p.res[0], &p.hist[0], &cols[0], &src[0], &claheRamp[0], width*claheWords*8, n, uint32(lim))
		return
	}
	for j := range width {
		for k, v := range cols[j*claheWords:][:claheWords] {
			p.hist[k] += v
		}
	}
	const top, ones = 0x8000800080008000, 0x0001000100010001
	lims := uint64(lim) * ones
	for i := range n {
		for c := range 3 {
			h := (*[64]uint64)(p.hist[64*c:])
			gone, in := (*[64]uint64)(cols[i*claheWords+64*c:]), (*[64]uint64)(cols[(i+width)*claheWords+64*c:])
			t := int(src[4*i+c])
			var kept uint64
			sum := func(from, to int) {
				for k := from; k < to; k++ {
					v := h[k&63] + in[k&63] - gone[k&63]
					h[k&63] = v
					// The lanes of at least lim (no lane reaches 2^15).
					m := (v | top) - lims
					m &= top
					m |= m - m>>15
					kept += v ^ (v^lims)&m
				}
			}
			at := t >> 2
			sum(0, at)
			low := kept
			sum(at, at+1)
			// The levels of word at to t: its last 3-t%4 lanes left out.
			low += (kept - low) << (48 - t&3*16) >> (48 - t&3*16)
			sum(at+1, 64)
			p.res[6*i+2*c] = uint16(kept * ones >> 48)
			p.res[6*i+2*c+1] = uint16(low * ones >> 48)
		}
	}
}

// claheStrips makes a strip of w by c.
func (w *windowStage) claheStrips(c *claheStrip) func(y0, y1 int) {
	row := func(y int) []uint8 { return w.ring[mirrorIndex(y, w.h)%len(w.ring)] }
	return func(y0, y1 int) {
		// Parts of whole blocks.
		blocks := (w.w + c.block() - 1) / c.block()
		parts := max(1, min(len(c.parts), blocks, (y1-y0)*w.w/(8<<10)))
		w.env.Parallel(parts, func(k int) {
			c.rows(&c.parts[k], k*blocks/parts*c.block(), min((k+1)*blocks/parts*c.block(), w.w), y0, y1, row, w.out.Pix, w.out.Stride)
		})
	}
}
