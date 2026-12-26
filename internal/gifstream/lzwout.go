package gifstream

import "encoding/binary"

// lzwOut packs LZW codes into the blocks of a GIF, the least significant
// bits first, some bytes at a time.
type lzwOut struct {
	bw   blockWriter
	acc  uint64
	nacc uint
	n    int
	out  [512]byte
}

func (o *lzwOut) start(bw blockWriter) { o.bw, o.acc, o.nacc, o.n = bw, 0, 0, 0 }

func (o *lzwOut) put(code uint32, width uint) {
	o.acc |= uint64(code) << (o.nacc & 63)
	if o.nacc += width; o.nacc >= 32 {
		o.word()
	}
}

func (o *lzwOut) word() {
	binary.LittleEndian.PutUint32(o.out[o.n:], uint32(o.acc))
	o.acc >>= 32
	o.nacc -= 32
	if o.n += 4; o.n == len(o.out) {
		o.bw.writeAll(o.out[:])
		o.n = 0
	}
}

// finish writes what is left, the last byte padded with zeros.
func (o *lzwOut) finish() {
	o.bw.writeAll(o.out[:o.n])
	for ; o.nacc > 0; o.nacc -= min(o.nacc, 8) {
		o.bw.WriteByte(byte(o.acc))
		o.acc >>= 8
	}
	o.n = 0
}
