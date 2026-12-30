//go:build amd64 && !purego

package ops

// sum16SIMD is sum16 with AVX2 (see useWindowSIMD), the same steps in the
// same order and precision; pix is the first of the pixels.
//
//go:noescape
func sum16SIMD(sum *[4]float64, pix *byte, xo, yo *[4]int, wx, wy *[4]float64)
