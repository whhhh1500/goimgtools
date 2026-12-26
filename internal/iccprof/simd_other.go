//go:build !amd64 || purego

package iccprof

var useSIMD = false

func matrixSIMD(pix *byte, n int, lin *[3][256]float64, m *[3][3]float64, e0, e1, e2 *encoding) {
	panic("unreachable")
}

func gridSIMD(dst, src *byte, n int, axes *[4]gridAxis, val *float32) { panic("unreachable") }
