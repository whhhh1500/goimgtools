//go:build amd64 && !purego

package ops

import "golang.org/x/sys/cpu"

// useWindowSIMD selects the AVX2 passes of CLAHE, Median and Rank, which
// give the same bytes as the Go code. The purego build tag leaves them out.
var useWindowSIMD = cpu.X86.HasAVX2

// claheSumSIMD adds the histograms of width columns from cols on to hist.
//
//go:noescape
func claheSumSIMD(hist, cols *uint64, width int)

// claheRunSIMD is the loop of claheRun over the n pixels of src: the column
// that leaves at cols, the one that comes in ahead bytes after it, each a
// column on from pixel to pixel; ramp is claheRamp.
//
//go:noescape
func claheRunSIMD(res *uint16, hist, cols *uint64, src *byte, ramp *uint16, ahead, n int, lim uint32)

// rankSIMD puts in dst, n times 32 bytes on from each other, the values
// that need of the window's size x size values, or more, are at least:
// rows are the window's rows at the leftmost column of the first pixel, a
// column 4 bytes. size is at most 15.
//
//go:noescape
func rankSIMD(dst *byte, rows **byte, size, n int, need uint32)

// tapsSIMD is convolvePacked for n bytes, a multiple of 16: tap i, the row
// taps[i] from its first byte on, weighs k[i], nt of them; alpha is cur's.
// With plain the sums are the levels, else they are divided by scale and
// offset is added. The sums must stay below 2^31, the weights below 2^15.
//
//go:noescape
func tapsSIMD(dst, cur *byte, taps **byte, k *int32, nt, n int, scale, offset float64, plain bool)

// kernelTapsSIMD is a row of kernelStage for n bytes, a multiple of 8: rows
// are the size rows of the window at the first pixel's leftmost tap, k the
// size x size weights. The bytes whose bit 7 is set in alpha, a pixel's,
// are cur's.
//
//go:noescape
func kernelTapsSIMD(dst, cur *byte, rows **byte, k *float32, size, n int, offset float32, alpha uint32)

// blendSIMD is blend of n bytes of d and c, a multiple of 8, into d.
//
//go:noescape
func blendSIMD(d, c *byte, f float32, n int)

// cubeSIMD is cubeRow for the n pixels of px, row and plane in bytes.
//
//go:noescape
func cubeSIMD(px *byte, n int, table *int16, steps *[3][256]cubeStep, row, plane int)

// mildSIMD is conv3.sharpenRow for n bytes, a multiple of 16, whose pixels
// all have neighbours; with alpha no colour comes out above its alpha.
//
//go:noescape
func mildSIMD(out, up, mid, down *byte, n int, alpha bool)
