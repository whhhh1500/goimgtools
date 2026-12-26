//go:build amd64 && !purego

package quant

import "golang.org/x/sys/cpu"

// useSIMD selects the AVX2 passes of this package, which give the same
// numbers as the Go code. The purego build tag leaves them out.
var useSIMD = cpu.X86.HasAVX2

// ditherSIMD is mapper.row, dithering, for the pixels from a.px on, a.n at
// most, in steps of a.dir (1 or -1): it stops before one that is not
// opaque and one whose cell has no list yet, and returns how many it did.
//
//go:noescape
func ditherSIMD(a *ditherRun) int

// assignSIMD adds the pixels from a.px on, a.n at most, to the sums of the
// centres nearest to them (see quantized.polish), and stops as ditherSIMD
// does.
//
//go:noescape
func assignSIMD(a *assignRun) int

// nearestSIMD is which of n entries (a multiple of 8) is the first of those
// nearest to the point t; d is its storage.
//
//go:noescape
func nearestSIMD(pal, t *[4]int16, n int, d *[256]int32) int

// activitySIMD is activity for n pixels, a multiple of 8, that have
// neighbours left and right.
//
//go:noescape
func activitySIMD(act *uint16, prev, cur, next *byte, n int)

// weightsSIMD is weights for n pixels, a multiple of 8, that have
// neighbours left and right.
//
//go:noescape
func weightsSIMD(wt *byte, row *byte, n int)

// countSIMD adds n opaque pixels, each weighing wt, to the opaque bins.
//
//go:noescape
func countSIMD(bins *bin, row, wt *byte, n int)

// cellSIMD is the first pass of searcher.fill over n entries (a multiple of
// 8) of pal, for the cell from lo to hi: it sets the bits of in, one an
// entry, of those no further from the cell at their nearest than the entry
// that is nearest at its furthest. near is its storage.
//
//go:noescape
func cellSIMD(pal, lo, hi *[4]int16, n int, near *[256]int32, in *[32]uint8)
