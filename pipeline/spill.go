package pipeline

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	spillChunk  = 1 << 20   // memory-mode allocation unit
	spillBufIO  = 256 << 10 // write buffer once on disk
	spillDirect = 32 << 10  // a write this long goes to the file without it
	spillPrefix = "goimgtools-*.spill"
)

// Spill is an append-then-read byte store. It keeps data in memory while the
// budget allows and moves everything to a temporary file the moment it does
// not, so its memory use stays bounded no matter how much is written.
// Writes must all happen before reads start (ReadAt may be interleaved with
// writes, but it flushes the write buffer first).
type Spill struct {
	env      *Env
	chunks   [][]byte
	reserved int64
	f        *os.File
	bw       *bufio.Writer
	size     int64
	err      error
	hint     int64 // the total Expect was told, 0 if it was not
	first    int64 // what is reserved for the first chunk, while in memory
}

// NewSpill returns an empty spill buffer that draws on env's budget.
func NewSpill(env *Env) *Spill { return &Spill{env: env} }

// Expect tells the spill how many bytes are going to be written in total.
// When that cannot fit in memory the spill goes to disk straight away,
// instead of filling memory up to the limit first. It is only a hint.
func (s *Spill) Expect(total int64) {
	s.hint = total
	if s.f != nil || s.err != nil || len(s.chunks) != 0 {
		return
	}
	need := (total + spillChunk - 1) / spillChunk * spillChunk
	if total < spillChunk {
		need = s.firstSize()
	}
	if s.reserve(need) {
		s.env.Budget.Release(need)
		return
	}
	// Where no file can be made, memory will do while the limit has room (see
	// Write): the image would fail otherwise.
	if err := s.toDisk(); err != nil {
		if s.f != nil || s.env.Budget.Reserve(need, "staged data") != nil {
			s.err = err
			return
		}
		s.env.Budget.Release(need)
	}
}

// firstSize is how large the first chunk is made: the data expected, where
// that is less than a chunk.
func (s *Spill) firstSize() int64 {
	if s.hint <= 0 {
		return spillChunk
	}
	return min(spillChunk, max(4<<10, (s.hint+4<<10-1)&^(4<<10-1)))
}

// reserve takes n bytes of memory for chunks, if there is room. A spill that
// is to hold no more than its write buffer to a file would take may go
// beyond the 1/32 of TryReserve, to an eighth of the limit: a file spares no memory.
func (s *Spill) reserve(n int64) bool {
	b := s.env.Budget
	if n > spillChunk || s.hint <= 0 || s.hint > spillBufIO || len(s.chunks) != 0 {
		return b.TryReserve(n)
	}
	return b.TryReserveWork(n)
}

// Size is the number of bytes written so far.
func (s *Spill) Size() int64 { return s.size }

// OnDisk reports whether the data has moved to a temporary file.
func (s *Spill) OnDisk() bool { return s.f != nil }

func (s *Spill) Write(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	if err := s.env.Err(); err != nil {
		return 0, err
	}
	n := len(p)
	for len(p) > 0 {
		if s.f != nil {
			if err := s.writeFile(p); err != nil {
				s.err = err
				return 0, err
			}
			break
		}
		// The room left in the last chunk: of the first, in what has been
		// reserved for it.
		room := 0
		if c := len(s.chunks); c == 1 {
			room = int(s.first) - len(s.chunks[0])
		} else if c > 1 {
			room = spillChunk - len(s.chunks[c-1])
		}
		if room == 0 {
			// The first chunk only as large as the data expected, and
			// charged as that: a small spill (a tile's JPEG, an icon's
			// image) does not take a whole chunk each time. More than was
			// expected makes it a whole one, like the others.
			need, grown := int64(spillChunk), len(s.chunks) == 1 && s.first < spillChunk
			if grown {
				need = spillChunk - s.first
			} else if len(s.chunks) == 0 {
				need = s.firstSize()
			}
			if !s.reserve(need) {
				err := s.toDisk()
				if err == nil {
					continue
				}
				// With no place for a file, memory while there is room.
				if s.f != nil || s.env.Budget.Reserve(need, "staged data") != nil {
					s.err = err
					return 0, err
				}
			}
			s.reserved += need
			switch {
			case grown:
				s.first = spillChunk
			case len(s.chunks) == 0:
				s.first = need
				s.chunks = append(s.chunks, make([]byte, 0, need))
			default:
				s.chunks = append(s.chunks, make([]byte, 0, spillChunk))
			}
			continue
		}
		last := &s.chunks[len(s.chunks)-1]
		k := min(len(p), room)
		*last = append(*last, p[:k]...)
		p = p[k:]
	}
	s.size += int64(n)
	return n, nil
}

func (s *Spill) toDisk() error {
	if err := s.env.Budget.Reserve(spillBufIO, "spill write buffer"); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.env.TempDir, spillPrefix)
	if err != nil {
		s.env.Budget.Release(spillBufIO)
		return fmt.Errorf("goimgtools: create temp file: %w", err)
	}
	s.f = f
	for _, c := range s.chunks {
		if err := s.writeFile(c); err != nil {
			return err
		}
	}
	s.chunks = nil
	s.env.Budget.Release(s.reserved)
	s.reserved = 0
	return nil
}

// writeFile appends p to the file. The write buffer is made for the first
// write that is short: a spill no byte goes to, or one written in long runs,
// does without.
func (s *Spill) writeFile(p []byte) error {
	if s.bw == nil {
		if len(p) >= spillDirect {
			_, err := s.f.Write(p)
			return err
		}
		if s.env.spare != nil {
			s.bw = s.env.spare.Swap(nil)
		}
		if s.bw != nil {
			s.bw.Reset(s.f)
		} else {
			s.bw = bufio.NewWriterSize(s.f, spillBufIO)
		}
	}
	_, err := s.bw.Write(p)
	return err
}

// dropBuffer leaves the write buffer, if there is one, to the next spill.
func (s *Spill) dropBuffer() {
	if s.bw != nil && s.env.spare != nil {
		s.bw.Reset(nil)
		s.env.spare.Store(s.bw)
	}
	s.bw = nil
}

// ReadAt reads len(p) bytes at off. It returns io.EOF only when reading past
// the end, like io.ReaderAt.
func (s *Spill) ReadAt(p []byte, off int64) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	if err := s.env.Err(); err != nil {
		return 0, err
	}
	if off < 0 {
		return 0, errors.New("goimgtools: negative spill offset")
	}
	if off >= s.size {
		if len(p) == 0 {
			return 0, nil
		}
		return 0, io.EOF
	}
	want := len(p)
	if rem := s.size - off; int64(want) > rem {
		p = p[:rem]
	}
	if s.f != nil {
		if s.bw != nil && s.bw.Buffered() > 0 {
			if err := s.bw.Flush(); err != nil {
				s.err = err
				return 0, err
			}
			s.dropBuffer() // most often, the writing is over
		}
		n, err := s.f.ReadAt(p, off)
		if err == nil && n < want {
			err = io.EOF
		}
		return n, err
	}
	n := 0
	for n < len(p) {
		ci, co := (off+int64(n))/spillChunk, (off+int64(n))%spillChunk
		n += copy(p[n:], s.chunks[ci][co:])
	}
	if n < want {
		return n, io.EOF
	}
	return n, nil
}

// Close frees the memory and deletes the temporary file, if any.
func (s *Spill) Close() error {
	var err error
	if s.f != nil {
		name := s.f.Name()
		err = s.f.Close()
		if rerr := os.Remove(name); err == nil {
			err = rerr
		}
		s.dropBuffer()
		s.f = nil
		s.env.Budget.Release(spillBufIO)
	}
	s.chunks = nil
	s.env.Budget.Release(s.reserved)
	s.reserved = 0
	if s.err == nil {
		s.err = errors.New("goimgtools: spill closed")
	}
	return err
}

// SeqReader reads a region of a Spill front to back through a small buffer,
// so per-row reads do not each become a system call.
type SeqReader struct {
	s        *Spill
	off, end int64
	buf      []byte
	r, w     int
}

// NewSeqReader reads [off, end) of s using a buffer of bufSize bytes (the
// caller accounts for it in the budget).
func NewSeqReader(s *Spill, off, end int64, bufSize int) *SeqReader {
	return &SeqReader{s: s, off: off, end: end, buf: make([]byte, bufSize)}
}

// Reset makes q read [off, end) of s, with the buffer it has.
func (q *SeqReader) Reset(s *Spill, off, end int64) {
	q.s, q.off, q.end, q.r, q.w = s, off, end, 0, 0
}

// ReadFull fills p completely or fails.
func (q *SeqReader) ReadFull(p []byte) error {
	for len(p) > 0 {
		if q.r == q.w {
			if q.off >= q.end {
				return io.ErrUnexpectedEOF
			}
			k := int(min(int64(len(q.buf)), q.end-q.off))
			if len(p) >= len(q.buf) { // large read: bypass the buffer
				k = int(min(int64(len(p)), q.end-q.off))
				n, err := q.s.ReadAt(p[:k], q.off)
				q.off += int64(n)
				if err != nil && n < k {
					return err
				}
				p = p[n:]
				continue
			}
			n, err := q.s.ReadAt(q.buf[:k], q.off)
			if err != nil && n < k {
				return err
			}
			q.off += int64(n)
			q.r, q.w = 0, n
		}
		c := copy(p, q.buf[q.r:q.w])
		q.r += c
		p = p[c:]
	}
	return nil
}
