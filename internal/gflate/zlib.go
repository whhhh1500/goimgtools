package gflate

import (
	"encoding/binary"
	"io"

	"github.com/whhhh1500/goimgtools/internal/adler"
)

// Zlib writes a zlib stream at the default level: the bytes Go 1.27's
// compress/zlib writes.
type Zlib struct {
	w       io.Writer
	fw      *Writer
	sum     adler.Digest
	started bool
	err     error
}

// NewZlib returns a Zlib writing to w.
func NewZlib(w io.Writer) *Zlib {
	fw, _ := NewWriter(w, DefaultCompression) // of a level it has: no error
	return &Zlib{w: w, fw: fw, sum: adler.New()}
}

// Reset starts a new stream to w, reusing z's memory.
func (z *Zlib) Reset(w io.Writer) {
	z.w, z.started, z.err = w, false, nil
	z.fw.Reset(w)
	z.sum.Reset()
}

func (z *Zlib) start() {
	if !z.started && z.err == nil {
		z.started = true
		_, z.err = z.w.Write([]byte{0x78, 0x9c})
	}
}

func (z *Zlib) Write(p []byte) (int, error) {
	if z.start(); z.err != nil {
		return 0, z.err
	}
	n, err := z.fw.Write(p)
	if err != nil {
		z.err = err
		return n, err
	}
	z.sum.Write(p)
	return n, nil
}

// Close ends the stream. It does not close the underlying writer.
func (z *Zlib) Close() error {
	if z.start(); z.err != nil {
		return z.err
	}
	if z.err = z.fw.Close(); z.err != nil {
		return z.err
	}
	var end [4]byte
	binary.BigEndian.PutUint32(end[:], z.sum.Sum32())
	_, z.err = z.w.Write(end[:])
	return z.err
}
