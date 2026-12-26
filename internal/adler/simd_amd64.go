//go:build !purego

package adler

import "golang.org/x/sys/cpu"

var useSIMD = cpu.X86.HasAVX2

// sumsSIMD adds n bytes, a multiple of 32, to the two sums, without taking
// a remainder.
//
//go:noescape
func sumsSIMD(a, b uint32, p *byte, n int) (a1, b1 uint32)
