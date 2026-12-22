// Package outbuf collects output of unknown size that is wanted in one
// slice at the end.
package outbuf

import (
	"fmt"
	"os"
)

// Buffer collects what is written to it: in memory while that is little,
// else in a temporary file, which is read at the end into a slice of
// exactly its size.
//
// Pieces kept in memory and put together at the end are there beside the
// result, and while the image is coded they let the heap grow by twice
// their size before the collector runs. A cover of 6855x9200 with two
// overlays, a JPEG of 13.6MB, took 49.0MB so (the whole program), and takes
// 37.0MB through a file, in the same time.
//
// A file that cannot be made, or takes no more (a full disk), is given up
// for memory.
type Buffer struct {
	dir   string
	max   int64
	mem   chunks // the output while there is no file
	tried bool   // a file: no other is
	f     *os.File
	size  int64  // bytes in f
	buf   []byte // what goes to f next
}

// fileBuf is how much is written to the file at a time.
const fileBuf = 256 << 10

// New returns an empty Buffer that keeps up to max bytes in memory and
// makes its file in dir (the system's temporary directory when empty).
func New(dir string, max int64) *Buffer { return &Buffer{dir: dir, max: max} }

func (o *Buffer) Write(p []byte) (int, error) {
	if o.f != nil && len(o.buf)+len(p) <= cap(o.buf) {
		o.buf = append(o.buf, p...)
		return len(p), nil
	}
	b := o.buf
	o.buf = b[:0]
	if err := o.put(b); err != nil {
		return 0, err
	}
	if err := o.put(p); err != nil {
		return 0, err
	}
	if !o.tried && o.mem.n > o.max {
		if err := o.toFile(); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

// toFile moves what is in memory to a file, if one can be made.
func (o *Buffer) toFile() error {
	o.tried = true
	f, err := os.CreateTemp(o.dir, "goimgtools-*.spill")
	if err != nil {
		return nil
	}
	mem := o.mem
	o.f, o.mem, o.buf = f, chunks{}, make([]byte, 0, fileBuf)
	for _, b := range append(mem.done, mem.cur) {
		if err := o.put(b); err != nil {
			return err
		}
	}
	return nil
}

// put adds b to the file, or to what is in memory when there is none. When
// the file does not take it, what the file holds goes back to memory.
func (o *Buffer) put(b []byte) error {
	if o.f != nil {
		_, err := o.f.WriteAt(b, o.size)
		if err == nil {
			o.size += int64(len(b))
			return nil
		}
		held := make([]byte, o.size)
		if _, rerr := o.f.ReadAt(held, 0); rerr != nil {
			return fmt.Errorf("goimgtools: write temp file: %w", err)
		}
		o.Close()
		o.mem = chunks{done: [][]byte{held}, n: o.size}
	}
	o.mem.add(b)
	return nil
}

// Bytes is everything written, in a slice of that size. Nothing is to be
// written after it.
func (o *Buffer) Bytes() ([]byte, error) {
	if o.f == nil {
		return o.mem.bytes(), nil
	}
	out := make([]byte, o.size+int64(len(o.buf)))
	if _, err := o.f.ReadAt(out[:o.size], 0); err != nil {
		return nil, fmt.Errorf("goimgtools: read temp file: %w", err)
	}
	copy(out[o.size:], o.buf)
	return out, nil
}

// Close deletes the file, if there is one.
func (o *Buffer) Close() {
	if o.f != nil {
		o.f.Close()
		os.Remove(o.f.Name())
		o.f = nil
	}
}

// chunks holds output in pieces that are never copied while it grows, each
// a quarter of what came before (64KB to 8MB), and puts them together once
// at the end. A bytes.Buffer copies itself into one twice as large as it
// grows, so it had allocated 2.4 times the result and held up to three
// times it at once, and what it returned took a quarter more than its
// length (a JPEG of 13.6MB: 32.5MB allocated, a slice of 16.8MB).
type chunks struct {
	done [][]byte
	cur  []byte
	n    int64
}

func (c *chunks) add(p []byte) {
	for len(p) > 0 {
		if len(c.cur) == cap(c.cur) {
			if c.cur != nil {
				c.done = append(c.done, c.cur)
			}
			c.cur = make([]byte, 0, min(8<<20, max(64<<10, c.n/4)))
		}
		k := copy(c.cur[len(c.cur):cap(c.cur)], p)
		c.cur, p, c.n = c.cur[:len(c.cur)+k], p[k:], c.n+int64(k)
	}
}

func (c *chunks) bytes() []byte {
	out := make([]byte, 0, c.n)
	for i, b := range c.done {
		out = append(out, b...)
		c.done[i] = nil
	}
	out = append(out, c.cur...)
	c.done, c.cur = nil, nil
	return out
}
