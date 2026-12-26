package ops

import (
	"encoding/binary"
	"unsafe"
)

const (
	rankMost  = 15 // the largest side rankSIMD does: its counts are bytes
	rankAlong = 8  // pixels it does at a time
	tapsAlong = 4  // pixels tapsSIMD does at a time
)

// windowRuns calls run for the pixels of a row of width of at least along,
// along or a multiple of it at a time, so that all are made: with rows set
// to where the window of the first starts in each row of win, dst where it
// goes and n how many. The window reaches r pixels to each side. Pixels
// whose windows are within the row are read from it, the last ones again
// when they are not a whole number of runs; those at the edges from pad,
// the edge repeated.
func windowRuns(win [][]uint8, dst []uint8, width, r, along int, rows []*uint8, pad []uint8, run func(dst *uint8, n int)) {
	if inside := width - 2*r; inside >= along {
		for i, row := range win {
			rows[i] = &row[:4*width][0]
		}
		run(&dst[4*r], inside/along*along)
		if inside%along != 0 {
			at := 4 * (inside - along)
			for i, row := range win {
				rows[i] = &row[at]
			}
			run(&dst[at+4*r], along)
		}
	}
	across := along + 2*r
	edge := func(x, n int) {
		var out [4 * rankAlong]uint8
		x0 := min(x, width-along)
		for i, row := range win {
			p := pad[4*i*across:][:4*across]
			rows[i] = &p[0]
			for j := range across {
				o := 4 * max(0, min(x0-r+j, width-1))
				binary.LittleEndian.PutUint32(p[4*j:], binary.LittleEndian.Uint32(row[o:]))
			}
		}
		run(&out[0], along)
		copy(dst[4*x:4*(x+n)], out[4*(x-x0):])
	}
	left, right := r, width-r
	if width-2*r < along {
		left, right = width, width // no window is within the row
	}
	for x := 0; x < left; x += along {
		edge(x, min(along, left-x))
	}
	for x := right; x < width; x += along {
		edge(x, min(along, width-x))
	}
}

// windowPad is the size of windowRuns' pad.
func windowPad(rows, r, along int) int { return 4 * rows * (along + 2*r) }

// rankMaker makes the rows of Median and Rank: with SIMD, for windows of at
// most rankMost a side, eight pixels at a time, each looked for on its own
// instead of moving a histogram along. (An opaque image's alpha comes out
// 255 as it went in.)
func rankMaker(width, r, rank, channels int) func() func(win [][]uint8, dst []uint8) {
	size := 2*r + 1
	return func() func(win [][]uint8, dst []uint8) {
		if !useWindowSIMD || size > rankMost || width < rankAlong {
			return func(win [][]uint8, dst []uint8) { medianRow(win, dst, width, r, rank, channels) }
		}
		pad, rows := make([]uint8, windowPad(size, r, rankAlong)), make([]*uint8, size) // 5KB at most
		need := uint32(size*size - rank)
		run := func(dst *uint8, n int) { rankSIMD(dst, &rows[0], size, n/rankAlong, need) }
		return func(win [][]uint8, dst []uint8) {
			windowRuns(win, dst, width, r, rankAlong, rows, pad, run)
		}
	}
}

// tapsMaker makes the rows of Convolve with SIMD, for the weights
// convolvePacked does and rows of at least tapsAlong pixels.
func tapsMaker(width, rx, ry, across int, ik []int64, scale, offset float64) func() func(win [][]uint8, dst []uint8) {
	return func() func(win [][]uint8, dst []uint8) {
		high := 2*ry + 1
		rows, pad := make([]*uint8, high), make([]uint8, windowPad(high, rx, tapsAlong))
		var k []int32
		var row, off []int
		for i, v := range ik {
			if v != 0 {
				k, row, off = append(k, int32(v)), append(row, i/across), append(off, 4*(i%across))
			}
		}
		if len(k) == 0 {
			k, row, off = []int32{0}, []int{0}, []int{0}
		}
		taps := make([]*uint8, len(k))
		plain := scale == 1 && offset == 0
		run := func(dst *uint8, n int) {
			for i := range taps {
				taps[i] = (*uint8)(unsafe.Add(unsafe.Pointer(rows[row[i]]), off[i]))
			}
			cur := (*uint8)(unsafe.Add(unsafe.Pointer(rows[ry]), 4*rx))
			tapsSIMD(dst, cur, &taps[0], &k[0], len(k), 4*n, scale, offset, plain)
		}
		return func(win [][]uint8, dst []uint8) {
			windowRuns(win, dst, width, rx, tapsAlong, rows, pad, run)
		}
	}
}
