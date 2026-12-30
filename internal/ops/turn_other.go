//go:build !amd64 || purego

package ops

func sum16SIMD(sum *[4]float64, pix *byte, xo, yo *[4]int, wx, wy *[4]float64) {
	panic("unreachable")
}
