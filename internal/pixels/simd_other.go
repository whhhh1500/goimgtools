//go:build !amd64 || purego

package pixels

var useSIMD = false

func expandSIMD(dst, src *byte, n int, turn bool)  { panic("unreachable") }
func packSIMD(dst, src *byte, n int, turn bool)    { panic("unreachable") }
func swapSIMD(dst, src *byte, n int, solid uint32) { panic("unreachable") }
func undeltaSIMD(row *byte, bpp, n int)            { panic("unreachable") }

func combineSIMD(dst, a, b *byte, n int, and bool)                  { panic("unreachable") }
func paintSIMD(px *byte, n int, add uint64, keep uint32) (done int) { panic("unreachable") }
func overSIMD(dst, src *byte, n int)                                { panic("unreachable") }
func overNRGBASIMD(dst, src *byte, n int)                           { panic("unreachable") }
func flattenSIMD(dst, src *byte, n int, ink uint64)                 { panic("unreachable") }
func reverseSIMD(dst, src *byte, n int)                             { panic("unreachable") }
func transposeSIMD(dst, src *byte, dstride, sstride, blocks int)    { panic("unreachable") }
func maxSIMD(dst, a, b *byte, n int)                                { panic("unreachable") }

func ycbcrSIMD(dst, y, cb, cr *byte, n int, half bool) { panic("unreachable") }
