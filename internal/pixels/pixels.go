// Package pixels holds the loops the readers and writers of several formats
// have in common: rows of three bytes a pixel made four and back, the order
// of the colours turned round, and the sums that undo a difference from the
// pixel before.
package pixels

import "encoding/binary"

// FromRGB makes the RGB pixels of src opaque RGBA pixels in dst, as many as
// both hold.
func FromRGB(dst, src []byte) { expand(dst, src, false) }

// FromBGR is FromRGB of pixels stored blue first.
func FromBGR(dst, src []byte) { expand(dst, src, true) }

func expand(dst, src []byte, turn bool) {
	n := min(len(dst)/4, len(src)/3)
	dst, src = dst[:4*n], src[:3*n]
	if k := (n - 2) &^ 7; useSIMD && k > 0 { // the last eight read four bytes past them
		expandSIMD(&dst[0], &src[0], k, turn)
		dst, src = dst[4*k:], src[3*k:]
	}
	r, b := 0, 2
	if turn {
		r, b = 2, 0
	}
	for ; len(dst) >= 4 && len(src) >= 3; dst, src = dst[4:], src[3:] {
		binary.LittleEndian.PutUint32(dst, uint32(src[r])|uint32(src[1])<<8|uint32(src[b])<<16|255<<24)
	}
}

// ToRGB puts the colours of the pixels of src, of four bytes, in dst, as
// many as both hold.
func ToRGB(dst, src []byte) { pack(dst, src, false) }

// ToBGR is ToRGB with the blue first.
func ToBGR(dst, src []byte) { pack(dst, src, true) }

func pack(dst, src []byte, turn bool) {
	n := min(len(dst)/3, len(src)/4)
	dst, src = dst[:3*n], src[:4*n]
	if k := (n - 2) &^ 7; useSIMD && k > 0 { // the last eight write four bytes past them
		packSIMD(&dst[0], &src[0], k, turn)
		dst, src = dst[3*k:], src[4*k:]
	}
	r, b := 0, 2
	if turn {
		r, b = 2, 0
	}
	for ; len(dst) >= 3 && len(src) >= 4; dst, src = dst[3:], src[4:] {
		dst[r], dst[1], dst[b] = src[0], src[1], src[2]
	}
}

// Swap copies the pixels of src, of four bytes, to dst (which may be src)
// with the first and the third byte of each changed over, and the fourth
// 255 when opaque.
func Swap(dst, src []byte, opaque bool) {
	n := min(len(dst)/4, len(src)/4)
	dst, src = dst[:4*n], src[:4*n]
	var solid uint32
	if opaque {
		solid = 255 << 24
	}
	if k := n &^ 7; useSIMD && k > 0 {
		swapSIMD(&dst[0], &src[0], k, solid)
		dst, src = dst[4*k:], src[4*k:]
	}
	for ; len(dst) >= 4 && len(src) >= 4; dst, src = dst[4:], src[4:] {
		v := binary.LittleEndian.Uint32(src)
		binary.LittleEndian.PutUint32(dst, v&0xff00ff00|v>>16&0xff|v&0xff<<16|solid)
	}
}

// Undelta adds to each byte of row the one bpp before it, from the second
// pixel on.
func Undelta(row []byte, bpp int) {
	i := bpp
	if useSIMD && (bpp == 3 || bpp == 4) {
		// Each step reads four bytes of the pixel after the one it does.
		if n := (len(row)-4)/bpp - 1; n > 0 {
			undeltaSIMD(&row[0], bpp, n)
			i += n * bpp
		}
	}
	for ; i < len(row); i++ {
		row[i] += row[i-bpp]
	}
}
