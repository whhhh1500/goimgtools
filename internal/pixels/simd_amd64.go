//go:build !purego

package pixels

import "golang.org/x/sys/cpu"

var useSIMD = cpu.X86.HasAVX2

// expandSIMD is expand of n pixels, a multiple of 8; it reads four bytes
// past them.
//
//go:noescape
func expandSIMD(dst, src *byte, n int, turn bool)

// packSIMD is pack of n pixels, a multiple of 8; it writes four bytes past
// them.
//
//go:noescape
func packSIMD(dst, src *byte, n int, turn bool)

// swapSIMD is Swap of n pixels, a multiple of 8, solid or'ed to each.
//
//go:noescape
func swapSIMD(dst, src *byte, n int, solid uint32)

// undeltaSIMD is Undelta of the n pixels after the first, of bpp bytes, 3
// or 4. It reads four bytes of the pixel after them and puts back what it
// writes there.
//
//go:noescape
func undeltaSIMD(row *byte, bpp, n int)

// combineSIMD is Combine of n bytes, a multiple of 32.
//
//go:noescape
func combineSIMD(dst, a, b *byte, n int, and bool)

// maxSIMD is Max of n bytes, a multiple of 32.
//
//go:noescape
func maxSIMD(dst, a, b *byte, n int)

// paintSIMD is Paint of n pixels, a multiple of 8, up to the eight with the
// first that is not opaque; it tells how many it did. add is what is added
// to each channel, a word each.
//
//go:noescape
func paintSIMD(px *byte, n int, add uint64, keep uint32) (done int)

// overSIMD is Over of n pixels, a multiple of 8.
//
//go:noescape
func overSIMD(dst, src *byte, n int)

// overNRGBASIMD is OverNRGBA of n pixels, a multiple of 8.
//
//go:noescape
func overNRGBASIMD(dst, src *byte, n int)

// flattenSIMD is Flatten of n pixels, a multiple of 8, ink a word a channel.
//
//go:noescape
func flattenSIMD(dst, src *byte, n int, ink uint64)

// reverseSIMD is Reverse of n pixels, a multiple of 8.
//
//go:noescape
func reverseSIMD(dst, src *byte, n int)

// transposeSIMD is Transpose of blocks times 8 pixels.
//
//go:noescape
func transposeSIMD(dst, src *byte, dstride, sstride, blocks int)

// ycbcrSIMD is YCbCr for n pixels, a multiple of 8.
//
//go:noescape
func ycbcrSIMD(dst, y, cb, cr *byte, n int, half bool)
