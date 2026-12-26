//go:build !amd64 || purego

package adler

const useSIMD = false

func sumsSIMD(a, b uint32, p *byte, n int) (a1, b1 uint32) { panic("unreachable") }
