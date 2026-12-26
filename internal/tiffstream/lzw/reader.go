// Copyright 2011 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the licenses/LICENSE-GO file.

// Package lzw is golang.org/x/image/tiff/lzw (v0.47.0) with two changes: a
// reader can be reused for the next stream (Reset) instead of allocating its
// 20KB of tables per TIFF strip, and it always reads through its own
// bufio.Reader, called directly instead of through an interface. The decoded
// bytes are the same.
package lzw // import "golang.org/x/image/tiff/lzw"

/*
This file was branched from src/pkg/compress/lzw/reader.go in the
standard library. Differences from the original are marked with "NOTE".

The tif_lzw.c file in the libtiff C library has this comment:

----
The 5.0 spec describes a different algorithm than Aldus
implements. Specifically, Aldus does code length transitions
one code earlier than should be done (for real LZW).
Earlier versions of this library implemented the correct
LZW algorithm, but emitted codes in a bit order opposite
to the TIFF spec. Thus, to maintain compatibility w/ Aldus
we interpret MSB-LSB ordered codes to be images written w/
old versions of this library, but otherwise adhere to the
Aldus "off by one" algorithm.
----

The Go code doesn't read (invalid) TIFF files written by old versions of
libtiff, but the LZW algorithm in this package still differs from the one in
Go's standard package library to accommodate this "off by one" in valid TIFFs.
*/

import (
	"encoding/binary"
	"errors"
	"io"
)

const (
	maxWidth           = 12
	litWidth           = 8 // of the codes that are bytes
	decoderInvalidCode = 0xffff
	flushBuffer        = 1 << maxWidth
)

// Reader decompresses TIFF-flavoured LZW data: codes most significant bit
// first, the first 256 of them bytes.
type Reader struct {
	// goimgtools: the input is buffered here, its bytes taken one at a
	// time without a call each (bufio's ReadByte was most of the time).
	r          io.Reader
	in         []byte
	inPos, inN int
	inErr      error
	bits       uint64 // the bits read and not used, the first highest
	nBits      uint
	width      uint
	err        error

	// The first 1<<litWidth codes are literal codes.
	// The next two codes mean clear and EOF.
	// Other valid codes are in the range [lo, hi] where lo := clear + 2,
	// with the upper bound incrementing on each code seen.
	// overflow is the code at which hi overflows the code width. NOTE: TIFF's LZW is "off by one".
	// last is the most recently seen code, or decoderInvalidCode.
	hi, overflow, last uint16

	// goimgtools: what a code stands for, as gifstream's lzwReader keeps
	// it: its length, its first byte, its last bytes (one to eight, the
	// earliest lowest: those past the last multiple of eight before its
	// end) and the code of what comes before them (a string of a multiple
	// of eight bytes, so its word is whole). The standard library's keeps
	// the last byte alone, and writes a string from its end a byte at a
	// time.
	length [1 << maxWidth]uint16
	first  [1 << maxWidth]uint8
	chunk  [1 << maxWidth]uint64
	before [1 << maxWidth]uint16

	// output holds what was decoded until it is read: flushBuffer bytes or
	// more, the last code whole, its last word going past it.
	output [2*flushBuffer + 8]byte
	toRead []byte // bytes to return from Read
}

const (
	clearCode = 1 << litWidth
	eofCode   = clearCode + 1
	// tableFull is the last code. It is never defined: the decoder stops
	// when it comes to it, and the "off by one" makes the encoder clear
	// the table before it could be used. A damaged stream that has it gets
	// two zeros, as from the reader this one was made from.
	tableFull = 1<<maxWidth - 1
)

// Size is about how much memory a Reader holds: its tables, its output
// and its input buffer.
const Size = 13*(1<<maxWidth) + 2*flushBuffer + inBuf

const inBuf = 32 << 10

// readByte returns the next input byte, as bufio.Reader's ReadByte does:
// an error only when no byte is left, the reader tried again on empty
// reads up to 100 times.
func (d *Reader) readByte() (byte, error) {
	if d.inPos < d.inN {
		b := d.in[d.inPos]
		d.inPos++
		return b, nil
	}
	if d.inErr != nil {
		err := d.inErr
		d.inErr = nil
		return 0, err
	}
	for i := 0; i < 100; i++ {
		n, err := d.r.Read(d.in)
		if n < 0 || n > len(d.in) {
			panic("lzw: reader returned an invalid count")
		}
		d.inPos, d.inN = 0, n
		if err != nil {
			d.inErr = err
		}
		if n > 0 {
			d.inPos = 1
			return d.in[0], nil
		}
		if err != nil {
			d.inErr = nil
			return 0, err
		}
	}
	return 0, io.ErrNoProgress
}

// topUp reads bytes one at a time until a code's bits are there.
func (d *Reader) topUp() error {
	for d.nBits < d.width {
		x, err := d.readByte()
		if err != nil {
			return err
		}
		d.bits |= uint64(x) << (56 - d.nBits)
		d.nBits += 8
	}
	return nil
}

func (d *Reader) Read(b []byte) (int, error) {
	for {
		if len(d.toRead) > 0 {
			n := copy(b, d.toRead)
			d.toRead = d.toRead[n:]
			return n, nil
		}
		if d.err != nil {
			return 0, d.err
		}
		d.decode()
	}
}

// decode decompresses bytes from r and leaves them in d.toRead.
func (d *Reader) decode() {
	o := 0
	bits, nBits, width := d.bits, d.nBits, d.width
	hi, last, overflow := d.hi, d.last, d.overflow
	out := &d.output
	for d.err == nil && o < flushBuffer {
		// The next code: eight bytes are taken at a time while eight are
		// buffered, else one by one.
		if nBits < width {
			if d.inN-d.inPos >= 8 {
				v := binary.BigEndian.Uint64(d.in[d.inPos:])
				k := (64 - nBits) >> 3
				bits |= v >> (nBits & 63)
				nBits += 8 * k
				bits &^= 1<<(64-nBits) - 1
				d.inPos += int(k)
			} else {
				d.bits, d.nBits, d.width = bits, nBits, width
				err := d.topUp()
				bits, nBits = d.bits, d.nBits
				if err != nil {
					if err == io.EOF {
						err = io.ErrUnexpectedEOF
					}
					d.err = err
					break
				}
			}
		}
		code := uint16(bits >> ((64 - width) & 63))
		bits <<= width & 63
		nBits -= width
		if code == clearCode || code == eofCode {
			if code == eofCode {
				d.err = io.EOF
				break
			}
			width = 1 + litWidth
			hi, overflow, last = eofCode, 1<<width, decoderInvalidCode
			continue
		}
		if code >= hi && code > clearCode {
			if code > hi {
				d.err = errors.New("lzw: invalid code")
				break
			}
			// The code being defined stands for what the last one does
			// followed by the first byte of that. (With no last code the
			// table is full, and this is tableFull.)
			if last != decoderInvalidCode {
				d.define(hi, last, d.first[last&tableFull])
			}
		}
		c := code & tableFull
		n := int(d.length[c])
		if n <= 8 {
			binary.LittleEndian.PutUint64(out[o:], d.chunk[c])
		} else {
			for at := o + (n-1)&^7; ; at -= 8 {
				binary.LittleEndian.PutUint64(out[at:], d.chunk[c])
				if at == o {
					break
				}
				c = d.before[c] & tableFull
			}
		}
		o += n
		if last != decoderInvalidCode && code != hi {
			d.define(hi, last, d.first[code&tableFull])
		}
		last = code
		if hi+2 >= overflow { // NOTE: a "+1" of the 2 is where TIFF's LZW differs from the standard algorithm.
			if width == maxWidth {
				last, hi = decoderInvalidCode, tableFull
				continue
			}
			width++
			overflow <<= 1
		}
		hi++
	}
	d.bits, d.nBits, d.width = bits, nBits, width
	d.hi, d.last, d.overflow = hi, last, overflow
	// Flush pending output.
	d.toRead = out[:o]
}

// define makes the code hi stand for what the code last stands for,
// followed by the byte b.
func (d *Reader) define(hi, last uint16, b uint8) {
	hi, last = hi&tableFull, last&tableFull
	size := d.length[last]
	if k := size & 7; k != 0 {
		d.chunk[hi] = d.chunk[last] | uint64(b)<<(8*k)
		d.before[hi] = d.before[last]
	} else {
		d.chunk[hi] = uint64(b)
		d.before[hi] = last
	}
	d.first[hi], d.length[hi] = d.first[last], size+1
}

var errClosed = errors.New("lzw: reader/writer is closed")

func (d *Reader) Close() error {
	d.err = errClosed // in case any Reads come along
	return nil
}

// NewReader returns a Reader of the data in r. The reader buffers its
// input, so it may read more from r than it needs.
func NewReader(r io.Reader) *Reader {
	d := &Reader{in: make([]byte, inBuf)}
	for i := range clearCode {
		d.length[i], d.first[i], d.chunk[i] = 1, uint8(i), uint64(i)
	}
	d.length[tableFull] = 2
	d.Reset(r)
	return d
}

// Reset makes d read a new stream from r, as a Reader newly made would.
func (d *Reader) Reset(r io.Reader) {
	d.r, d.inPos, d.inN, d.inErr = r, 0, 0, nil
	d.bits, d.nBits, d.err, d.toRead = 0, 0, nil, nil
	d.width = 1 + litWidth
	d.hi, d.overflow = eofCode, 1<<d.width
	d.last = decoderInvalidCode
}
