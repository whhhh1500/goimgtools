//go:build !amd64 || purego

package pngstream

var unfilterSIMD = false

func upSIMD(cur, up *byte, n int)         { panic("unreachable") }
func avgSIMD(cur, up *byte, bpp, n int)   { panic("unreachable") }
func paethSIMD(cur, up *byte, bpp, n int) { panic("unreachable") }
