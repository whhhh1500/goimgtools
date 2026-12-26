//go:build !amd64 || purego

package vp8lenc

var useSIMD = false

func residualsSIMD(mode int, cur, up *uint32, n int, out *uint32) { panic("unreachable") }

func matchSIMD(a, b *uint32, n int) int { panic("unreachable") }

func boxSIMD(p *uint32, off *[16]int32) uint32 { panic("unreachable") }
