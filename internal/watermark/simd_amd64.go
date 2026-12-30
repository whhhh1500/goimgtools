//go:build amd64 && !purego

package watermark

import "golang.org/x/sys/cpu"

// useSIMD selects the AVX2 passes of this package, which give the same
// numbers to the bit as the Go code. The purego build tag leaves them out.
var useSIMD = cpu.X86.HasAVX2

// lumaSIMD is lumaRow for n pixels, a multiple of 8.
//
//go:noescape
func lumaSIMD(l *float64, mn, mx, px *byte, n int)

// addBytesSIMD adds the n bytes (a multiple of 8) of b to acc, or takes them
// away.
//
//go:noescape
func addBytesSIMD(acc *uint32, b *byte, n int, less bool)

// squaresSIMD makes sum and sum2 the sums of the count rows and of their
// squares, for n columns, a multiple of 8.
//
//go:noescape
func squaresSIMD(sum, sum2 *float64, rows **float64, count, n int)

// markSIMD is markRun for n pixels, a multiple of 4.
//
//go:noescape
func markSIMD(dst, src *byte, a *markRun, fa, fb *float64, n int)

// lanesSIMD is fftPlan.transform of eight arrays of n numbers at once,
// after its bit reversal: a holds the first of each, then the second...
//
//go:noescape
func lanesSIMD(a *complex64, n int, tw *complex64, inverse bool)

// rowsInSIMD puts eight rows of n numbers, stride bytes apart, into buf as
// lanesSIMD wants them, bit-reversed by rev; n is a multiple of 4.
//
//go:noescape
func rowsInSIMD(buf, a *complex64, stride int, rev *int32, n int)

// turnSIMD transposes count times 4 x 4 numbers: row i of each at
// src + i*srcRow bytes, going to dst + i*dstRow, the next ones srcStep and
// dstStep further.
//
//go:noescape
func turnSIMD(dst, src *complex64, dstRow, srcRow, dstStep, srcStep, count int)

// placesSIMD is mapping.places for n pixels, a multiple of 4; affine: the
// last row of m is (0, 0, 1).
//
//go:noescape
func placesSIMD(at *int32, m *mapping, y, x float64, n int, affine bool)

// sampleSIMD is sample at n places, a multiple of 4; q is halfRow(w).
//
//go:noescape
func sampleSIMD(out *float64, m *float32, w, h, q int, fy, fx *float64, n int)

// slideSIMD is slide for n numbers, a multiple of 8.
//
//go:noescape
func slideSIMD(out *float32, sums *float64, in, gone *float32, by float64, n int)

// aboveSIMD counts for each of n numbers of v (a multiple of 8) how many of
// the count edges are less.
//
//go:noescape
func aboveSIMD(dst *byte, v, edges *float32, count, n int)

// foldSIMD adds v[i] and one to acc[at[i]], where at[i] is not below 0, for
// n numbers.
//
//go:noescape
func foldSIMD(acc *[2]float64, at *int32, v *float64, n int)

// takeSIMD takes two blocks of src (rows stride bytes apart), localBlock/2
// apart, and their sums, in the order of their rows.
//
//go:noescape
func takeSIMD(blk *[2]block, src *float64, stride int, sums *[2]float64)

// shapeSIMD makes a of blk's two blocks, their means out, windowed: the
// real and the imaginary parts.
//
//go:noescape
func shapeSIMD(a *complex64, blk *[2]block, mean *[2]float64, win *[localBlock]float64)

// sizesSIMD is twice the magnitudes of the spectra of the two blocks a is
// the transform of (see whitener.load).
//
//go:noescape
func sizesSIMD(mag *[2]block, a *complex64)

// evenSIMD divides the two spectra by sm + base + 1e-9 and puts them
// together again.
//
//go:noescape
func evenSIMD(dst, a *complex64, sm *[2]block, base *block)

// box3SIMD is box3Wrap; by is 9.
//
//go:noescape
func box3SIMD(dst, v, tmp *block, by float32)

// layRealSIMD adds a's real parts, windowed, to a block of out (rows stride
// bytes apart); layImagSIMD the imaginary ones.
//
//go:noescape
func layRealSIMD(out *float64, stride int, a *complex64, win *[localBlock]float64)

//go:noescape
func layImagSIMD(out *float64, stride int, a *complex64, win *[localBlock]float64)

// slide64SIMD is slide in double precision, for n numbers, a multiple of 4.
//
//go:noescape
func slide64SIMD(out, sums, in, gone *float64, by float64, n int)

// cmulSIMD multiplies a by b (cmul), n numbers, a multiple of 4.
//
//go:noescape
func cmulSIMD(a, b *complex64, n int)

// fastMarkSIMD is fastAmp.run for n pixels, a multiple of 8.
//
//go:noescape
func fastMarkSIMD(dst, src *byte, sum, lo, hi *uint16, sum2 *uint32, f *float32, a *fastAmp, n int)

// swapSIMD is FastPart.swap for n columns, a multiple of 8.
//
//go:noescape
func swapSIMD(sum, lo, hi *uint16, sum2 *uint32, old, in *byte, n int)
