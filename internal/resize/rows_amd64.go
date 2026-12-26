//go:build amd64 && !purego

package resize

import "golang.org/x/sys/cpu"

// useRowSIMD selects the AVX2 passes of this file, which give the same
// bytes as the Go code. The purego build tag leaves them out.
var useRowSIMD = cpu.X86.HasAVX2

// sumsSIMD makes acc the sums of n pixels, a multiple of 4, from pixel at
// on: of taps rows, each times the weight of its contrib.
//
//go:noescape
func sumsSIMD(acc *[4]float64, rows **[4]float64, contribs *contrib, taps, at, n int)

// putSIMD is put to 8 bits of n pixels, a multiple of 4.
//
//go:noescape
func putSIMD(dst *byte, acc *[4]float64, n int, inv float64)

// pillowAcrossSIMD is a row of pillowResize.across: n pixels.
//
//go:noescape
func pillowAcrossSIMD(dst, src *byte, first, count, k *int32, ksize, n int)

// pillowDownSIMD is pillowResize.downRow for n bytes, a multiple of 16, of
// taps rows.
//
//go:noescape
func pillowDownSIMD(dst *byte, rows **byte, k *int32, taps, n int)

// linearSIMD is linTable.row up to the first of the n pixels that is not
// opaque; it tells how many that is.
//
//go:noescape
func linearSIMD(row *[4]float64, n int, decode *float32) (done int)

// nrgbaRowSIMD is readRow of n pixels, a multiple of 4, of an NRGBA image
// at pix.
//
//go:noescape
func nrgbaRowSIMD(out *[4]float64, pix *byte, n int)
