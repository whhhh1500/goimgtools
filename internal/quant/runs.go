package quant

import (
	"sync"
	"unsafe"
)

// shortPalette is the entries of a palette at 16 bits a coordinate, which
// they fit, and entries far from everything after them, so that there are
// a multiple of eight.
func shortPalette(pal [][4]int32) [][4]int16 {
	s := make([][4]int16, (len(pal)+7)&^7)
	for i := range s {
		s[i] = [4]int16{-8000, -8000, -8000, -8000}
	}
	for i, p := range pal {
		s[i] = [4]int16{int16(p[0]), int16(p[1]), int16(p[2]), int16(p[3])}
	}
	return s
}

// ditherRun is what ditherSIMD goes by: the first pixel, where its index
// goes and how busy the image is there; the errors passed on to it and,
// in the next row, to the pixel before it; the opaque slab of the searcher,
// its lists and its palette, whose first entry has the index first; the
// tables chanCoord and shares.
type ditherRun struct {
	px, dst      *uint8
	act          *uint16
	cur, nxt     *[4]int32
	slab         *uint32
	chunks       *[]uint8
	pal          *[4]int16
	coords       *[3][256]int32
	shares       *uint32
	n, dir       int
	limit, first int32
}

// assignRun is what assignSIMD goes by: the first pixel and its weight; the
// searcher, as for ditherRun; and each centre's weight and sums.
type assignRun struct {
	px, wt *uint8
	n      int
	slab   *uint32
	chunks *[]uint8
	pal    *[4]int16
	coords *[3][256]int32
	count  *int64
	sum    *[4]int64
}

// shares is, for each activity a above calmActivity, the factor that gives
// ds * errorPerAct / ((a - calmActivity) * colorScale), whole, for a sum ds
// of up to 2^15 as the upper 32 bits of a product.
var shares = sync.OnceValue(func() *[8*2*255 + 1]uint32 {
	t := new([8*2*255 + 1]uint32)
	for a := calmActivity + 1; a < len(t); a++ {
		t[a] = uint32(1<<32/uint64((a-calmActivity)*colorScale/errorPerAct) + 1)
	}
	return t
})

// run maps the opaque pixels of a row from pixel x on, in the direction
// dir, n at most, and returns how many it did: none where the cells or the
// lists of their colours are not made yet.
func (m *mapper) run(src, dst []byte, act []uint16, x, dir, n int) int {
	s, first := m.s, 0
	if m.solid != nil {
		s, first = m.solid, m.first
	}
	slab := s.slabs[alphaSlabs]
	if !useSIMD || slab == nil || len(s.pool) == 0 {
		return 0
	}
	return ditherSIMD(&ditherRun{
		px: &src[4*x], dst: &dst[x], act: &act[x], cur: &m.cur[x+1], nxt: &m.nxt[x+1-dir],
		slab: &slab[0], chunks: &s.pool[0], pal: &s.short[0], coords: &chanCoord, shares: &m.shares[0],
		n: n, dir: dir, limit: m.limit, first: int32(first),
	})
}

// centreSums are the pixels a worker of polish has given to each centre:
// their weight, and the sums of their coordinates, weighted.
type centreSums struct {
	wt  []int64
	sum [][4]int64
}

// add adds the pixels of a row, those that are not fully transparent: the
// opaque ones to the centres of first, the others to those of rest, whose
// first is centre solid. With no centres for opaque pixels only (solid is
// 0), first is rest.
func (c *centreSums) add(px []byte, first, rest *searcher, solid int) {
	const most = 128
	var wts [most]uint8
	prev, pi := uint32(0), -1
	var t [4]int32
	for x0 := 0; x0 < len(px)/4; x0 += most {
		wt := wts[:min(most, len(px)/4-x0)]
		weights(wt, px, x0)
		for x := 0; x < len(wt); x++ {
			i := 4 * (x0 + x)
			p := px[i : i+4 : i+4]
			if p[3] == 0 {
				continue
			}
			key := pixKey(p)
			if pi < 0 || key != prev {
				if slab := first.slabs[alphaSlabs]; useSIMD && p[3] == 255 && slab != nil && len(first.pool) > 0 {
					if n := assignSIMD(&assignRun{
						px: &p[0], wt: &wt[x], n: len(wt) - x,
						slab: &slab[0], chunks: &first.pool[0], pal: &first.short[0], coords: &chanCoord,
						count: &c.wt[0], sum: &c.sum[0],
					}); n > 0 {
						x += n - 1
						pi = -1
						continue
					}
				}
				t = coords(p[0], p[1], p[2], p[3])
				prev = key
				if p[3] == 255 {
					pi = first.nearest(t[0], t[1], t[2], t[3])
				} else {
					pi = solid + rest.nearest(t[0], t[1], t[2], t[3])
				}
			}
			n := int64(wt[x])
			c.wt[pi] += n
			a := &c.sum[pi]
			a[0] += n * int64(t[0])
			a[1] += n * int64(t[1])
			a[2] += n * int64(t[2])
			a[3] += n * int64(t[3])
		}
	}
}

// opaqueRow adds a row of opaque pixels to the bins.
func opaqueRow(bins []bin, row []byte) {
	const most = 128
	var wts [most]uint8
	bins = bins[:opaqueBins]
	for x0 := 0; x0 < len(row)/4; x0 += most {
		wt := wts[:min(most, len(row)/4-x0)]
		weights(wt, row, x0)
		px := row[4*x0:][:4*len(wt)]
		if useSIMD {
			countSIMD(unsafe.SliceData(bins), &px[0], &wt[0], len(wt))
			continue
		}
		for x, n := range wt {
			p := px[4*x : 4*x+4 : 4*x+4]
			q := &bins[int(p[0]>>3)<<11|int(p[1]>>2)<<5|int(p[2]>>3)]
			if q.n < binCap {
				q.n += uint32(n)
				q.v[0] += int32(p[0]&7) * int32(n)
				q.v[1] += int32(p[1]&3) * int32(n)
				q.v[2] += int32(p[2]&7) * int32(n)
			}
		}
	}
}

// weights is smoothWeight of the pixels of row from x0 on.
func weights(wt, row []byte, x0 int) {
	w := len(row) / 4
	x := 0
	if x0 == 0 && len(wt) > 0 {
		wt[0] = uint8(smoothWeight(row, 0))
		x = 1
	}
	if n := (min(len(wt), w-1-x0) - x) &^ 7; useSIMD && n > 0 {
		weightsSIMD(&wt[x], &row[4*(x0+x)], n)
		x += n
	}
	for ; x < len(wt); x++ {
		wt[x] = uint8(smoothWeight(row, 4*(x0+x)))
	}
}
