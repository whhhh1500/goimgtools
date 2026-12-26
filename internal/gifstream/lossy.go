package gifstream

import "image/color"

// Lossy LZW: the LZW encoder lengthens the current string with a pixel
// whose colour is close enough to the image's, not only with the exact
// one, and so finds longer strings in its dictionary: fewer codes for the
// same pixels. This is the idea of the lossy mode of gifsicle (by Kornel
// Lesiński, described at kornel.ski/lossygif); the code here was written
// from that description.
//
// At each pixel the encoder looks at the strings the dictionary has that
// continue the current one. The exact pixel is taken when one of them has
// it; otherwise the one whose colour is nearest the pixel's, if it is
// within the threshold. What the substitution changed is carried, halved,
// to the next pixel, so that small errors do not add up to a shift of
// colour along a run. A transparent pixel, and the transparent index, are
// only ever matched exactly. All the arithmetic is on integers, so that
// the output is the same on every processor.
//
// The codes, their widths and the clear codes follow compress/lzw's
// encoder: a decoder sees an ordinary GIF stream.

// lzwMaxCode is the last code a GIF stream may use.
const lzwMaxCode = 1<<12 - 1

// lossyLZW encodes the pixels of one frame at a time.
type lossyLZW struct {
	out         lzwOut
	lit         uint
	width       uint
	clear       uint32
	hi          uint32
	overflow    uint32
	cur         uint32
	started     bool
	threshold   int32 // squared colour distance
	transparent int
	pal         [256][3]int32
	err         [3]int32
	// The strings that continue string c by one pixel are, oldest first,
	// first[c], next[first[c]] and so on (0: no more), the last of them
	// last[c]; pix is the pixel each adds.
	first, last, next [1 << 12]uint16
	pix               [1 << 12]uint8
	// table finds the one that adds a given pixel, as deferLZW's.
	table [deferTableSize]uint32
}

// reset starts a frame of palette pal written with literal width lit;
// transparent is -1 when the frame has no transparent index.
func (z *lossyLZW) reset(bw blockWriter, lit uint, pal color.Palette, transparent, threshold int) {
	z.out.start(bw)
	z.lit = lit
	z.clear = 1 << lit
	z.width = lit + 1
	z.hi, z.overflow = z.clear+1, z.clear<<1
	z.started = false
	z.threshold = int32(threshold * threshold)
	z.transparent = transparent
	z.err = [3]int32{}
	for i := range z.pal {
		z.pal[i] = [3]int32{}
	}
	for i, c := range pal {
		if i >= len(z.pal) {
			break
		}
		r, g, b, _ := c.RGBA()
		z.pal[i] = [3]int32{int32(r >> 8), int32(g >> 8), int32(b >> 8)}
	}
	z.forget()
	z.put(z.clear)
}

// forget empties the dictionary.
func (z *lossyLZW) forget() {
	clear(z.first[:])
	clear(z.table[:])
}

func (z *lossyLZW) put(code uint32) { z.out.put(code, z.width) }

// inc counts the code just implied, as compress/lzw's incHi; false when
// the dictionary was full and has been cleared.
func (z *lossyLZW) inc() bool {
	z.hi++
	if z.hi == z.overflow {
		z.width++
		z.overflow <<= 1
	}
	if z.hi == lzwMaxCode {
		z.put(z.clear)
		z.width, z.hi, z.overflow = z.lit+1, z.clear+1, z.clear<<1
		z.forget()
		return false
	}
	return true
}

// write encodes the next pixels of the frame.
func (z *lossyLZW) write(pix []byte) {
	if len(pix) == 0 {
		return
	}
	if !z.started {
		z.started = true
		z.cur = uint32(pix[0])
		pix = pix[1:]
	}
	cur := z.cur
	e0, e1, e2 := z.err[0], z.err[1], z.err[2]
	table := &z.table
next:
	for _, p := range pix {
		key := cur<<8 | uint32(p)
		h := deferHash(key)
		for {
			t := table[h]
			if t>>12 == key && t != 0 {
				cur = t & lzwMaxCode
				e0, e1, e2 = e0>>1, e1>>1, e2>>1
				continue next
			}
			if t == 0 {
				break
			}
			h = (h + 1) & deferTableMask
		}
		if c := z.first[cur&lzwMaxCode]; c != 0 && z.threshold > 0 && int(p) != z.transparent {
			want := &z.pal[p]
			w0, w1, w2 := want[0]+e0, want[1]+e1, want[2]+e2
			best, q := z.threshold+1, uint16(0)
			for ; c != 0; c = z.next[c&lzwMaxCode] {
				v := &z.pal[z.pix[c&lzwMaxCode]]
				dr, dg, db := v[0]-w0, v[1]-w1, v[2]-w2
				if d := dr*dr + dg*dg + db*db; d < best && int(z.pix[c&lzwMaxCode]) != z.transparent {
					best, q = d, c
				}
			}
			if q != 0 {
				v := &z.pal[z.pix[q&lzwMaxCode]]
				e0, e1, e2 = (w0-v[0])>>1, (w1-v[1])>>1, (w2-v[2])>>1
				cur = uint32(q)
				continue
			}
		}
		z.put(cur)
		if z.inc() {
			hi, c := uint16(z.hi), cur&lzwMaxCode
			table[h] = key<<12 | z.hi
			if z.first[c] == 0 {
				z.first[c] = hi
			} else {
				z.next[z.last[c]&lzwMaxCode] = hi
			}
			z.last[c], z.next[hi&lzwMaxCode], z.pix[hi&lzwMaxCode] = hi, 0, p
		}
		cur = uint32(p)
		e0, e1, e2 = e0>>1, e1>>1, e2>>1
	}
	z.cur, z.err = cur, [3]int32{e0, e1, e2}
}

// close ends the frame: the last string, the end code, the last bits.
func (z *lossyLZW) close() {
	if z.started {
		z.put(z.cur)
		z.inc()
	}
	z.put(z.clear + 1)
	z.out.finish()
}
