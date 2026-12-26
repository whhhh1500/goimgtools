package lzw

import (
	"encoding/binary"
	"io"
)

// goimgtools addition: the encoder of TIFF's LZW, as libtiff's (tif_lzw.c)
// writes it: codes most significant bit first, 256 the clear code and 257
// the end, the code width growing from 9 to 12 bits as the table fills,
// one code before the table outgrows it ("early change", which the
// decoder's lag of one code makes the same moment), and the table cleared
// when it is full.

const (
	codeClear = 256
	codeEOI   = 257
	codeFirst = 258
	codeMax   = 4095
	// The hash table: open addressing, keys of 20 bits (a code and a byte)
	// above the code they have, 0 for none (no key with a code is 0: the
	// codes start at 258).
	tableBits = 14
	tableSize = 1 << tableBits
	tableMask = tableSize - 1
	invalid   = 0xffffffff
)

func hash(key uint32) uint32 { return key * 0x9e3779b1 >> (32 - tableBits) }

// Writer is an LZW encoder of TIFF's kind.
type Writer struct {
	w     io.Writer
	bits  uint64
	nBits uint
	width uint
	next  uint32 // the next code to assign
	prev  uint32 // the code of the bytes so far, or invalid
	table [tableSize]uint32
	n     int // the bytes in out
	out   [4096]byte
	err   error
}

// NewWriter returns an encoder writing to w. Close writes the end.
func NewWriter(w io.Writer) *Writer {
	e := new(Writer)
	e.Reset(w)
	return e
}

// Reset starts a new stream to w, as NewWriter, reusing e's memory.
func (e *Writer) Reset(w io.Writer) {
	e.w, e.prev, e.err = w, invalid, nil
	e.bits, e.nBits, e.n = 0, 0, 0
	e.reset()
	e.emit(codeClear)
}

func (e *Writer) reset() {
	clear(e.table[:])
	e.width, e.next = 9, codeFirst
}

// emit writes a code of the current width.
func (e *Writer) emit(c uint32) {
	e.bits = e.bits<<(e.width&63) | uint64(c)
	if e.nBits += e.width; e.nBits >= 32 {
		e.nBits -= 32
		binary.BigEndian.PutUint32(e.out[e.n:], uint32(e.bits>>e.nBits))
		if e.n += 4; e.n == len(e.out) {
			e.flush()
		}
	}
}

func (e *Writer) flush() {
	if e.err == nil && e.n > 0 {
		_, e.err = e.w.Write(e.out[:e.n])
	}
	e.n = 0
}

// grow takes the code just assigned into account: the table cleared when
// it is full, the width widened when the next code needs it.
func (e *Writer) grow() {
	e.next++
	if e.next == codeMax-1 {
		e.emit(codeClear)
		e.reset()
		return
	}
	if e.next > 1<<e.width-1 {
		e.width++
	}
}

func (e *Writer) Write(p []byte) (int, error) {
	if e.err != nil {
		return 0, e.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	prev := e.prev
	i := 0
	if prev == invalid {
		prev, i = uint32(p[0]), 1
	}
	table := &e.table
loop:
	for _, b := range p[i:] {
		key := prev<<8 | uint32(b)
		h := hash(key)
		for {
			t := table[h&tableMask]
			if t>>12 == key && t != 0 {
				prev = t & 0xfff
				continue loop
			}
			if t == 0 {
				break
			}
			h++
		}
		e.emit(prev)
		table[h&tableMask] = key<<12 | e.next
		e.grow()
		prev = uint32(b)
	}
	e.prev = prev
	return len(p), e.err
}

// Close writes the last code, the end code and the last bits. It does not
// close the underlying writer.
func (e *Writer) Close() error {
	if e.err != nil {
		return e.err
	}
	if e.prev != invalid {
		e.emit(e.prev)
		e.prev = invalid
		// As libtiff: the table grows by the code it would have added.
		e.next++
		if e.next == codeMax-1 {
			e.emit(codeClear)
			e.width = 9
		} else if e.next > 1<<e.width-1 {
			e.width++
		}
	}
	e.emit(codeEOI)
	e.flush()
	// The last bits, padded with zeros to a byte.
	for e.bits <<= 8; e.nBits > 0; e.nBits -= min(e.nBits, 8) {
		e.out[e.n] = byte(e.bits >> e.nBits)
		e.n++
	}
	e.flush()
	return e.err
}
