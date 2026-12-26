//go:build !purego

package iccprof

import "golang.org/x/sys/cpu"

var useSIMD = cpu.X86.HasAVX2

// matrixSIMD is Convert, of a profile of curves and a matrix, of the n
// NRGBA pixels at pix, a multiple of 4, but for those of alpha 0.
//
//go:noescape
func matrixSIMD(pix *byte, n int, lin *[3][256]float64, m *[3][3]float64, e0, e1, e2 *encoding)

// gridSIMD is (*lutGrid).at of the n pixels at src, one at least. The grid
// has four floats to read at each of its points.
//
//go:noescape
func gridSIMD(dst, src *byte, n int, axes *[4]gridAxis, val *float32)
