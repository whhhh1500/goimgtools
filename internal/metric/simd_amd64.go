//go:build amd64 && !purego

package metric

import "golang.org/x/sys/cpu"

// useSIMD selects the AVX passes of SSIM: four places at a time, the same
// products added in the same order, so that every sum is the same number.
var useSIMD = cpu.X86.HasAVX2

// acrossSIMD is across for n places, a multiple of 4.
//
//go:noescape
func acrossSIMD(dst, src, wt *float64, n int)

// downwardSIMD is downward for n places, a multiple of 4, from the 11 rows
// whose starts rows holds.
//
//go:noescape
func downwardSIMD(dst *float64, rows **float64, wt *float64, n int)

// lumaSIMD is the luma of n opaque pixels, a multiple of 4, of row: each
// 0.299 of red and 0.587 of green, then 0.114 of blue, added in that order.
//
//go:noescape
func lumaSIMD(dst *float64, row *byte, n int)

// productsSIMD puts a², b² and ab of n values, a multiple of 4, in aa, bb
// and ab.
//
//go:noescape
func productsSIMD(aa, bb, ab, a, b *float64, n int)

// ratiosSIMD puts in dst SSIM's ratio at n places, a multiple of 4, from
// the five filtered quantities, each stride values after the one before
// it from q on (means of x and y, of x² and y², of xy); c holds C1 and C2.
//
//go:noescape
func ratiosSIMD(dst, q *float64, stride, n int, c *[2]float64)

// levelsSIMD adds n pixels, a multiple of 8 and at most 65536, to l.
//
//go:noescape
func levelsSIMD(l *Levels, row *byte, n int)

// differSIMD adds the differences of n pixels, a multiple of 8, to d.
//
//go:noescape
func differSIMD(d *Differences, a, b *byte, n int)

// laplaceSIMD is Laplacian at n places, a multiple of 16, that have
// neighbours left and right.
//
//go:noescape
func laplaceSIMD(dst *uint16, up, mid, down *byte, n int)

// binsSIMD is Bins.Add for n pixels.
//
//go:noescape
func binsSIMD(b *Bins, row *byte, n int)
