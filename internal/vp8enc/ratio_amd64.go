//go:build !purego

package vp8enc

import "golang.org/x/sys/cpu"

var useRatioSIMD = cpu.X86.HasAVX2

// ssimRatiosSIMD sets out to the SSIM of each of k windows, a multiple of 4,
// from the source's sums, those of the other and the total weights, as
// ssimRatio does.
//
//go:noescape
func ssimRatiosSIMD(out *[100]float64, k int, s *planeSums, y, yy, xy, w *[100]uint32)
