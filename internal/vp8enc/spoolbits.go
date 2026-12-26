package vp8enc

import (
	"encoding/binary"
	"io"
)

// The spool's own coding: plain bits, the first the lowest. Arithmetic
// coding with the default probabilities made it a little smaller, and took
// as long as coding the file did, twice: to write it and to read it.
//
// A block is a 0 when it has no coefficients; else a 1, the position of its
// last one in four bits, and the coefficients up to that. A coefficient of
// at most 6 is as many ones, a zero, and, but for 0, its sign; a larger one
// seven ones and then a zero, how much it is above 7 in six bits, and its
// sign, or, above 70, a one and sixteen bits.

// bitOut writes bits to out through a small buffer.
type bitOut struct {
	acc uint64
	n   uint // bits in acc, under 32 between calls
	buf []byte
	k   int // bytes in buf
	out io.Writer
	err error
}

func (b *bitOut) init(out io.Writer, buf []byte) { *b = bitOut{out: out, buf: buf} }

// put writes the low n bits of v, which has no others; n is 32 at most.
func (b *bitOut) put(v uint32, n uint) {
	b.acc |= uint64(v) << (b.n & 63)
	if b.n += n; b.n >= 32 {
		if b.k+4 > len(b.buf) {
			b.drain()
		}
		binary.LittleEndian.PutUint32(b.buf[b.k:], uint32(b.acc))
		b.k += 4
		b.acc >>= 32
		b.n -= 32
	}
}

func (b *bitOut) drain() {
	if b.k > 0 && b.err == nil {
		_, b.err = b.out.Write(b.buf[:b.k])
	}
	b.k = 0
}

// finish writes what is left, to a whole byte.
func (b *bitOut) finish() error {
	if b.k+4 > len(b.buf) {
		b.drain()
	}
	for ; b.n > 0; b.n -= min(b.n, 8) {
		b.buf[b.k] = byte(b.acc)
		b.k++
		b.acc >>= 8
	}
	b.drain()
	return b.err
}

// smallLevel is how the levels of -6 to 6 are written: the bits, and above
// them, from bit 8 on, how many they are.
var smallLevel = func() (t [13]uint16) {
	for v := range 7 {
		code := uint16(1)<<v - 1
		if v == 0 {
			t[6] = 1 << 8
			continue
		}
		t[6+v] = code | uint16(v+2)<<8
		t[6-v] = code | 1<<(v+1) | uint16(v+2)<<8
	}
	return t
}()

// levelOf is what the next eight bits begin with: a level of -6 to 6 plus
// 8, and above it, from bit 4 on, how many bits it is; 0 for a larger one.
var levelOf = func() (t [256]uint8) {
	for i, c := range smallLevel {
		n := c >> 8
		for b := int(c & 0xff); b < 256; b += 1 << n {
			t[b] = uint8(i+2) | uint8(n)<<4
		}
	}
	return t
}()

// spoolBlock writes the coefficients first to last of a block.
func (b *bitOut) spoolBlock(first, last int, lv *[16]int16) {
	if last < first {
		b.put(0, 1)
		return
	}
	b.put(1|uint32(last)<<1, 5)
	for _, l := range lv[first : last+1] {
		if i := uint(int(l) + 6); i < uint(len(smallLevel)) {
			c := uint32(smallLevel[i])
			b.put(c&0xff, uint(c>>8))
			continue
		}
		v, sign := uint32(l), uint32(0)
		if l < 0 {
			v, sign = uint32(-int32(l)), 1
		}
		if v <= 70 {
			b.put(0x7f|(v-7)<<8|sign<<14, 15)
		} else {
			b.put(0xff|uint32(uint16(l))<<8, 24)
		}
	}
}

// spoolModes writes a macroblock's entry in a row's modes: whether it has
// no coefficients, whether its luma is predicted in 4x4 blocks, and its
// modes (the 16x16 one in modes[0] when it is not).
func (b *bitOut) spoolModes(skip, i4 bool, modes *[16]uint8, uvMode uint8) {
	var v uint32
	if skip {
		v = 1
	}
	if !i4 {
		b.put(v|uint32(modes[0])<<2|uint32(uvMode)<<4, 6)
		return
	}
	b.put(v|2|uint32(uvMode)<<2, 4)
	for i := 0; i < 16; i += 8 {
		var m uint32
		for k, p := range modes[i : i+8] {
			m |= uint32(p) << (4 * k)
		}
		b.put(m, 32)
	}
}

// bitIn reads bits from a part of a store through a buffer. Past the end
// they are zeros.
type bitIn struct {
	acc      uint64
	n        uint // bits of acc that are read
	buf      []byte
	r, k     int
	sp       *store
	off, end int64
	err      error
}

// init reads bytes off..end of sp.
func (b *bitIn) init(sp *store, off, end int64, buf []byte) {
	*b = bitIn{sp: sp, off: off, end: end, buf: buf}
}

// fill makes the bits of acc 56 or more.
func (b *bitIn) fill() {
	if b.r+8 <= b.k {
		b.acc |= binary.LittleEndian.Uint64(b.buf[b.r:]) << (b.n & 63)
		b.r += int(63-b.n) >> 3
		b.n |= 56
		return
	}
	for ; b.n < 56; b.n += 8 {
		if b.r == b.k {
			b.load()
		}
		if b.r < b.k {
			b.acc |= uint64(b.buf[b.r]) << (b.n & 63)
			b.r++
		}
	}
}

func (b *bitIn) load() {
	b.r, b.k = 0, 0
	k := int(min(int64(len(b.buf)), b.end-b.off))
	if k <= 0 || b.err != nil {
		return
	}
	n, err := b.sp.ReadAt(b.buf[:k], b.off)
	if n < k {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		b.err = err
		return
	}
	b.off += int64(n)
	b.k = n
}

// take returns the next n bits, 32 at most.
func (b *bitIn) take(n uint) uint32 {
	if b.n < n {
		b.fill()
	}
	v := uint32(b.acc & (1<<(n&63) - 1))
	b.acc >>= n & 63
	b.n -= n
	return v
}

// block is the inverse of spoolBlock: it reads the coefficients from first
// on into lv and returns the position of the last, or -1.
func (b *bitIn) block(first int, lv *[16]int16) int {
	if b.take(1) == 0 {
		return -1
	}
	last := int(b.take(4))
	for i := first; i <= last; i++ {
		if b.n < 24 {
			b.fill()
		}
		n := uint(8)
		if t := levelOf[b.acc&0xff]; t != 0 {
			lv[i&15] = int16(t&15) - 8
			n = uint(t >> 4)
		} else if b.acc&0x80 == 0 {
			v := int16(b.acc>>8&63) + 7
			if b.acc>>14&1 != 0 {
				v = -v
			}
			lv[i&15] = v
			n = 15
		} else {
			lv[i&15] = int16(uint16(b.acc >> 8))
			n = 24
		}
		b.acc >>= n & 63
		b.n -= n
	}
	return last
}

// modes is the inverse of spoolModes.
func (b *bitIn) modes(modes *[16]uint8) (skip, i4 bool, uvMode uint8) {
	v := b.take(4)
	if v&2 == 0 {
		modes[0] = uint8(v >> 2)
		return v&1 != 0, false, uint8(b.take(2))
	}
	for i := 0; i < 16; i += 8 {
		m := b.take(32)
		for k := range modes[i : i+8] {
			modes[i+k] = uint8(m >> (4 * k) & 15)
		}
	}
	return v&1 != 0, true, uint8(v >> 2)
}
