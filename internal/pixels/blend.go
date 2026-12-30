package pixels

import (
	"encoding/binary"
	"image/color"
)

// Loops that put pixels of four bytes, red first, over each other or in
// another order.

// Combine makes dst the bitwise AND, or else the OR, of a and b, which are
// at least as long. dst may be a or b, or start before them in the same
// memory.
func Combine(dst, a, b []byte, and bool) {
	n := len(dst)
	a, b = a[:n], b[:n]
	i := 0
	if k := n &^ 31; useSIMD && k > 0 {
		combineSIMD(&dst[0], &a[0], &b[0], k, and)
		i = k
	}
	if and {
		for ; i+8 <= n; i += 8 {
			binary.LittleEndian.PutUint64(dst[i:], binary.LittleEndian.Uint64(a[i:])&binary.LittleEndian.Uint64(b[i:]))
		}
		for ; i < n; i++ {
			dst[i] = a[i] & b[i]
		}
		return
	}
	for ; i+8 <= n; i += 8 {
		binary.LittleEndian.PutUint64(dst[i:], binary.LittleEndian.Uint64(a[i:])|binary.LittleEndian.Uint64(b[i:]))
	}
	for ; i < n; i++ {
		dst[i] = a[i] | b[i]
	}
}

// Max makes each byte of dst the larger of those of a and b, which are at
// least as long. dst may be a or b, or start before them in the same memory.
func Max(dst, a, b []byte) {
	n := len(dst)
	a, b = a[:n], b[:n]
	i := 0
	if k := n &^ 31; useSIMD && k > 0 {
		maxSIMD(&dst[0], &a[0], &b[0], k)
		i = k
	}
	for ; i+8 <= n; i += 8 {
		// Eight at once: the top bit of each byte of ge tells that a's is
		// not less than b's, by the lower seven bits where the top ones
		// are the same.
		const top = 0x8080808080808080
		x, y := binary.LittleEndian.Uint64(a[i:]), binary.LittleEndian.Uint64(b[i:])
		ge := (x&^y | ^(x^y)&((x|top)-y&^top)) & top
		mask := ge >> 7 * 255
		binary.LittleEndian.PutUint64(dst[i:], x&mask|y&^mask)
	}
	for ; i < n; i++ {
		dst[i] = max(a[i], b[i])
	}
}

// Paint puts the colour c at alpha a over the opaque pixels px starts with,
// each channel (c*a + p*(255-a) + 127) / 255, and returns the rest, from
// the first pixel that is not opaque on.
func Paint(px []byte, c [3]byte, a uint8) []byte {
	sa, keep := uint32(a), 255-uint32(a)
	add := [3]uint32{uint32(c[0])*sa + 127, uint32(c[1])*sa + 127, uint32(c[2])*sa + 127}
	if n := len(px) / 4 &^ 7; useSIMD && n > 0 {
		words := uint64(add[0]) | uint64(add[1])<<16 | uint64(add[2])<<32 | uint64(255*sa+127)<<48
		px = px[4*paintSIMD(&px[0], n, words, keep):]
	}
	for len(px) >= 4 && px[3] == 255 {
		px[0] = uint8((uint32(px[0])*keep + add[0]) / 255)
		px[1] = uint8((uint32(px[1])*keep + add[1]) / 255)
		px[2] = uint8((uint32(px[2])*keep + add[2]) / 255)
		px = px[4:]
	}
	return px
}

// Over puts the pixels of src over those of dst, as many, both with their
// alpha multiplied in, as image/draw does an *image.RGBA on another.
func Over(dst, src []byte) {
	n := min(len(dst), len(src)) / 4
	dst, src = dst[:4*n], src[:4*n]
	if k := n &^ 7; useSIMD && k > 0 {
		overSIMD(&dst[0], &src[0], k)
		dst, src = dst[4*k:], src[4*k:]
	}
	for ; len(dst) >= 4 && len(src) >= 4; dst, src = dst[4:], src[4:] {
		a := (0xffff - uint32(src[3])*0x101) * 0x101
		dst[0] = uint8((uint32(dst[0])*a/0xffff + uint32(src[0])*0x101) >> 8)
		dst[1] = uint8((uint32(dst[1])*a/0xffff + uint32(src[1])*0x101) >> 8)
		dst[2] = uint8((uint32(dst[2])*a/0xffff + uint32(src[2])*0x101) >> 8)
		dst[3] = uint8((uint32(dst[3])*a/0xffff + uint32(src[3])*0x101) >> 8)
	}
}

// OverNRGBA is Over for pixels of src whose alpha is not multiplied in, as
// image/draw does an *image.NRGBA on an *image.RGBA.
func OverNRGBA(dst, src []byte) {
	n := min(len(dst), len(src)) / 4
	dst, src = dst[:4*n], src[:4*n]
	if k := n &^ 7; useSIMD && k > 0 {
		overNRGBASIMD(&dst[0], &src[0], k)
		dst, src = dst[4*k:], src[4*k:]
	}
	for ; len(dst) >= 4 && len(src) >= 4; dst, src = dst[4:], src[4:] {
		sa := uint32(src[3]) * 0x101
		if sa == 0 {
			continue // the pixel stays
		}
		a := (0xffff - sa) * 0x101
		dst[0] = uint8((uint32(dst[0])*a/0xffff + uint32(src[0])*sa/0xff) >> 8)
		dst[1] = uint8((uint32(dst[1])*a/0xffff + uint32(src[1])*sa/0xff) >> 8)
		dst[2] = uint8((uint32(dst[2])*a/0xffff + uint32(src[2])*sa/0xff) >> 8)
		dst[3] = uint8((uint32(dst[3])*a/0xffff + sa) >> 8)
	}
}

// Flatten makes dst the pixels of src, whose alpha is not multiplied in,
// over the colour ink, opaque: each channel (p*a + ink*(255-a)) / 255.
func Flatten(dst, src []byte, ink [3]byte) {
	n := min(len(dst), len(src)) / 4
	dst, src = dst[:4*n], src[:4*n]
	if k := n &^ 7; useSIMD && k > 0 {
		flattenSIMD(&dst[0], &src[0], k, uint64(ink[0])|uint64(ink[1])<<16|uint64(ink[2])<<32)
		dst, src = dst[4*k:], src[4*k:]
	}
	for ; len(dst) >= 4 && len(src) >= 4; dst, src = dst[4:], src[4:] {
		a := uint32(src[3])
		dst[0] = uint8((uint32(src[0])*a + uint32(ink[0])*(255-a)) / 255)
		dst[1] = uint8((uint32(src[1])*a + uint32(ink[1])*(255-a)) / 255)
		dst[2] = uint8((uint32(src[2])*a + uint32(ink[2])*(255-a)) / 255)
		dst[3] = 255
	}
}

// Reverse makes dst the pixels of src, as many, in the opposite order. The
// two must not overlap.
func Reverse(dst, src []byte) {
	n := min(len(dst), len(src)) / 4
	dst, src = dst[:4*n], src[:4*n]
	if k := n &^ 7; useSIMD && k > 0 {
		reverseSIMD(&dst[0], &src[4*(n-k)], k)
		dst, src = dst[4*k:], src[:4*(n-k)]
	}
	for ; len(dst) >= 4; dst = dst[4:] {
		binary.LittleEndian.PutUint32(dst, binary.LittleEndian.Uint32(src[len(src)-4:]))
		src = src[:len(src)-4]
	}
}

// TransposeRows is the number of rows Transpose reads.
const TransposeRows = 8

// Transpose writes the pixels of eight rows, sstride bytes apart from
// src[s0] on, as columns: those of pixel x of the rows, first row first, at
// d0 + x*dstride of dst. Either stride may be negative. It does as many of
// the n pixels, a multiple of eight, as the processor has a faster way for
// (none or nearly all) and returns their number.
func Transpose(dst, src []byte, d0, s0, dstride, sstride, n int) int {
	n &^= 7
	if !useSIMD || n <= 0 {
		return 0
	}
	// The corners of what is read and written.
	_, _ = src[s0+4*n-1], src[s0+7*sstride+4*n-1]
	_, _ = src[s0], src[s0+7*sstride]
	_, _ = dst[d0+31], dst[d0+(n-1)*dstride+31]
	_, _ = dst[d0], dst[d0+(n-1)*dstride]
	transposeSIMD(&dst[d0], &src[s0], dstride, sstride, n/8)
	return n
}

// YCbCr makes dst the opaque pixels of a row of YCbCr samples as
// color.YCbCrToRGB makes them, a sample of colour to each pixel or, with
// half, to each two. It reports whether it did: only where the processor
// does several at once, else image/draw is as fast.
func YCbCr(dst, y, cb, cr []byte, half bool) bool {
	if !useSIMD {
		return false
	}
	n := len(y)
	dst = dst[:4*n]
	c := n
	if half {
		c = (n + 1) / 2
	}
	cb, cr = cb[:c], cr[:c]
	x := n &^ 7
	if x > 0 {
		ycbcrSIMD(&dst[0], &y[0], &cb[0], &cr[0], x, half)
	}
	for ; x < n; x++ {
		c := x
		if half {
			c /= 2
		}
		r, g, b := color.YCbCrToRGB(y[x], cb[c], cr[c])
		dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = r, g, b, 255
	}
	return true
}
