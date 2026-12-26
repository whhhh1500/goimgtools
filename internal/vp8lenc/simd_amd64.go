//go:build !purego

package vp8lenc

import "golang.org/x/sys/cpu"

// useSIMD selects the AVX2 versions of residuals, of matchLen past its first
// pixels and of looking through the box of near distances.
var useSIMD = cpu.X86.HasAVX2

// residualsSIMD is residuals of the n pixels at cur, a multiple of 8, those
// above them at up, by predictor mode, 0 to 13.
//
//go:noescape
func residualsSIMD(mode int, cur, up *uint32, n int, out *uint32)

// matchSIMD is how many of the n pixels at a, a multiple of 8, are those at
// b before the first that is not.
//
//go:noescape
func matchSIMD(a, b *uint32, n int) int

// boxSIMD has bit i set where the pixel at p is the one at the i-th of the
// 16 places of off, counted in pixels from p.
//
//go:noescape
func boxSIMD(p *uint32, off *[16]int32) uint32
