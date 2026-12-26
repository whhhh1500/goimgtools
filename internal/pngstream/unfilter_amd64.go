//go:build amd64 && !purego

package pngstream

import "golang.org/x/sys/cpu"

var unfilterSIMD = cpu.X86.HasAVX2

// upSIMD adds the n bytes, a multiple of 32, at up to those at cur.
//
//go:noescape
func upSIMD(cur, up *byte, n int)

// avgSIMD and paethSIMD undo the filters on the n pixels from cur on, of
// bpp bytes, 3 or 4, the first of the row before them at cur-bpp; up is the
// row above, at the same place. They read four bytes of the pixel after
// them and put back what they write there.
//
//go:noescape
func avgSIMD(cur, up *byte, bpp, n int)

//go:noescape
func paethSIMD(cur, up *byte, bpp, n int)
