package gifstream

import "encoding/binary"

// deferLZW is a lossless LZW encoder that, when its dictionary is full,
// keeps coding with it instead of clearing it (the "deferred clear" GIF
// decoders accept: the standard library's, browsers', gifsicle's). On an
// image whose patterns stay the same, the full dictionary keeps finding
// long strings where a cleared one would start over; on one whose patterns
// change, clearing is better: the animation encoder codes a frame both
// ways and keeps the smaller (as gifsicle does).
//
// Codes and widths are compress/lzw's up to the point it would clear, and
// with clearWhenFull beyond: the very same bytes. The encoder never
// defines code 4095, which a decoder does define, and so never uses an
// entry the decoder lacks.
type deferLZW struct {
	out      lzwOut
	lit      uint
	width    uint
	clear    uint32
	hi       uint32 // the last code defined (or implied), as compress/lzw's
	overflow uint32
	full     bool
	cur      uint32
	started  bool
	// Once the dictionary is full it is cleared when the pixels per code
	// (an average over the last codes, in 1/256) fall below clearBelow/256
	// of what they were then; never with clearBelow 0, at once with
	// clearWhenFull.
	clearBelow uint32
	run, avg   uint32 // pixels of the code being built; their average
	atFull     uint32
	table      [deferTableSize]uint32 // key<<12 | code; 0 for none
}

const (
	deferTableBits = 14
	deferTableSize = 1 << deferTableBits
	deferTableMask = deferTableSize - 1

	clearWhenFull = 1<<32 - 1
)

// deferHash is the place of a key in the table.
func deferHash(key uint32) uint32 { return key * 0x9e3779b1 >> (32 - deferTableBits) }

func (z *deferLZW) reset(bw blockWriter, lit uint, clearBelow uint32) {
	z.out.start(bw)
	z.lit, z.clearBelow = lit, clearBelow
	z.run, z.avg = 0, 0
	z.clear = 1 << lit
	z.started = false
	z.forget()
	z.put(z.clear)
}

// forget empties the dictionary and starts the codes again.
func (z *deferLZW) forget() {
	clear(z.table[:])
	z.width = z.lit + 1
	z.hi, z.overflow = z.clear+1, z.clear<<1
	z.full, z.atFull = false, 0
}

func (z *deferLZW) put(code uint32) { z.out.put(code, z.width) }

// write codes the next pixels. It reports false, coding none of them, when
// one does not fit the width of a literal.
func (z *deferLZW) write(pix []byte) bool {
	if len(pix) == 0 {
		return true
	}
	if z.lit < 8 && anyAbove(pix, uint8(z.clear-1)) {
		return false
	}
	if !z.started {
		z.cur, z.started, z.run = uint32(pix[0]), true, 1
		pix = pix[1:]
	}
	// The string being built and where it started in locals, kept in
	// registers.
	cur, start := z.cur, -int(z.run)
	table := &z.table
next:
	for i, p := range pix {
		lit := uint32(p)
		key := cur<<8 | lit
		h := deferHash(key)
		for {
			t := table[h]
			if t>>12 == key && t != 0 {
				cur = t & lzwMaxCode
				continue next
			}
			if t == 0 {
				break
			}
			h = (h + 1) & deferTableMask
		}
		z.put(cur)
		cur = lit
		// The average length of the codes, over about the last sixteen.
		z.avg += uint32(i-start)<<8/16 - z.avg/16
		start = i
		if !z.full {
			// Define the string just ended plus lit, as the decoder does.
			if z.inc() {
				table[h] = key<<12 | z.hi
			} else if z.clearBelow == clearWhenFull {
				z.put(z.clear)
				z.forget()
			} else {
				z.atFull = max(z.avg, 1)
			}
		} else if z.avg*256 < z.atFull*z.clearBelow {
			z.put(z.clear)
			z.forget()
		}
	}
	z.cur, z.run = cur, uint32(len(pix)-start)
	return true
}

// anyAbove reports whether one of pix is more than most, which is one less
// than a power of two.
func anyAbove(pix []byte, most uint8) bool {
	var all uint64
	i := 0
	for ; i+8 <= len(pix); i += 8 {
		all |= binary.LittleEndian.Uint64(pix[i:])
	}
	for ; i < len(pix); i++ {
		all |= uint64(pix[i])
	}
	return all&^(uint64(most)*0x0101010101010101) != 0
}

// inc implies the next code, as compress/lzw's incHi but for clearing:
// false once the dictionary is full (code 4095 is never defined here).
func (z *deferLZW) inc() bool {
	if z.full {
		return false
	}
	z.hi++
	if z.hi == z.overflow {
		z.width++
		z.overflow <<= 1
	}
	if z.hi == lzwMaxCode {
		z.full = true
		return false
	}
	return true
}

func (z *deferLZW) close() {
	if z.started {
		z.put(z.cur)
		// The decoder counts this code before the end.
		if was := z.full; !z.inc() && !was && z.clearBelow == clearWhenFull {
			z.put(z.clear)
			z.forget()
		}
	}
	z.put(z.clear + 1)
	z.out.finish()
}
