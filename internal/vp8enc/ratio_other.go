//go:build !amd64 || purego

package vp8enc

const useRatioSIMD = false

func ssimRatiosSIMD(out *[100]float64, k int, s *planeSums, y, yy, xy, w *[100]uint32) {
	panic("unreachable")
}
