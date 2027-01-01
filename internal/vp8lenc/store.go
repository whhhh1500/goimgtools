package vp8lenc

import (
	"slices"
	"sync"
	"unsafe"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// store is where the larger buffers of an encoder come from and go back to
// when they are done with, for the next use. The variants of pass one are
// tried one after the other (race.try), and pass two makes a dozen splits:
// left to the collector, which runs again only when the heap is twice what
// was in use the last time, what each leaves would stay in memory beside
// what the next one takes.
//
// It hands out parts of blocks: what is left of one stays for the next, and
// parts next to each other that have come back are one again.
//
// The budget does not count what is here: a buffer is reserved for by whom
// it is handed to, as if it were made.
type store struct {
	mu     sync.Mutex
	blocks []*block
	stats  []*stats // done with, see newStats
	opts   []*optimal
	rd     *pipeline.SeqReader
}

// Keep is the working memory of encodings that follow one another (the
// frames of an animation, an alpha plane coded in several ways), which then
// take it but once: see Options.Keep. The zero value is ready.
type Keep struct{ s store }

type block struct {
	mem  []uint32
	free []span // in order, none next to each other
	top  int    // the elements from here on were never handed out
	used bool   // since the last trim
}

// span is the elements from at to end of a block.
type span struct{ at, end int }

// storeLeast is the smallest buffer worth keeping, in elements.
const storeLeast = 1 << 10

// ensure sees to it that there is room for several buffers of n elements in
// all: in one piece, or else in the parts there are, if they come to a
// quarter more (one that then fits in none gets a block of its own).
func (s *store) ensure(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	free := 0
	for _, b := range s.blocks {
		for _, f := range b.free {
			free += f.end - f.at
		}
	}
	if b, _ := s.find(n); b == nil && free < n+n/4 {
		s.blocks = append(s.blocks, &block{mem: make([]uint32, n), free: []span{{0, n}}})
	}
}

// find is the smallest free part with room for n elements.
func (s *store) find(n int) (in *block, at int) {
	least := 0
	for _, b := range s.blocks {
		for i, f := range b.free {
			if l := f.end - f.at; l >= n && (in == nil || l < least) {
				in, at, least = b, i, l
			}
		}
	}
	return in, at
}

// get returns n elements, all zero.
func (s *store) get(n int) []uint32 {
	if n < storeLeast {
		return make([]uint32, n)
	}
	s.mu.Lock()
	b, i := s.find(n)
	if b == nil {
		b, i = &block{mem: make([]uint32, n), free: []span{{0, n}}}, 0
		s.blocks = append(s.blocks, b)
	}
	b.used = true
	f := &b.free[i]
	at := f.at
	if f.at += n; f.at == f.end {
		b.free = slices.Delete(b.free, i, i+1)
	}
	// What was never handed out is zero, and is not to be written to: of
	// a buffer that is not filled the system then need not provide the rest.
	dirty := min(max(b.top-at, 0), n)
	b.top = max(b.top, at+n)
	s.mu.Unlock()
	p := b.mem[at : at+n : at+n]
	clear(p[:dirty])
	return p
}

// trim drops the blocks the encoding just over made no use of, so that a
// Keep holds no more than one encoding takes.
func (s *store) trim() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blocks = slices.DeleteFunc(s.blocks, func(b *block) bool { return !b.used })
	for _, b := range s.blocks {
		b.used = false
	}
}

// put takes back buffers nobody uses any more, whole. One that is not from
// here is left to the collector.
func (s *store) put(bufs ...[]uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range bufs {
		if cap(p) < storeLeast {
			continue
		}
		for _, b := range s.blocks {
			at := uintptr(unsafe.Pointer(unsafe.SliceData(p))) - uintptr(unsafe.Pointer(unsafe.SliceData(b.mem)))
			if at < uintptr(len(b.mem))*4 { // (before the block: wrapped round)
				b.put(span{int(at / 4), int(at/4) + cap(p)})
				break
			}
		}
	}
}

func (b *block) put(n span) {
	i := 0
	for i < len(b.free) && b.free[i].at < n.at {
		i++
	}
	if i < len(b.free) && b.free[i].at == n.end {
		n.end = b.free[i].end
		b.free = slices.Delete(b.free, i, i+1)
	}
	if i > 0 && b.free[i-1].end == n.at {
		b.free[i-1].end = n.end
		return
	}
	b.free = slices.Insert(b.free, i, n)
}

// grow returns p's elements in a buffer of n, the rest zero, and takes p
// back.
func (s *store) grow(p []uint32, n int) []uint32 {
	g := s.get(n)
	copy(g, p)
	s.put(p)
	return g
}

// getAs is get for n values of a type of 4 bytes or fewer, or made of such,
// that has no pointers. The buffer goes back with putAs.
func getAs[T uint8 | uint16 | matchEnd](s *store, n int) []T {
	if n == 0 {
		return nil
	}
	p := s.get(wordsOf[T](n))
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(p))), n)
}

// putAs takes back a buffer of getAs's.
func putAs[T uint8 | uint16 | matchEnd](s *store, p []T) {
	if n := wordsOf[T](cap(p)); n >= storeLeast {
		s.put(unsafe.Slice((*uint32)(unsafe.Pointer(unsafe.SliceData(p))), n))
	}
}

// wordsOf is how many elements of a store n values take.
func wordsOf[T any](n int) int {
	var v T
	return (n*int(unsafe.Sizeof(v)) + 3) / 4
}

// newStats is newStats with one that is done with, if there is any for as
// many caches (which are then the same, see paramsFor).
func (s *store) newStats(cacheBits []uint) *stats {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, st := range s.stats {
		if len(st.cands) == len(cacheBits) {
			s.stats = slices.Delete(s.stats, i, i+1)
			st.reset()
			return st
		}
	}
	return newStats(cacheBits)
}

// optimal is newOptimal with one that is done with, if there is any.
func (s *store) optimal() *optimal {
	n := len(s.opts) - 1
	if n < 0 {
		return newOptimal()
	}
	o := s.opts[n]
	s.opts = s.opts[:n]
	return o
}

func (s *store) putStats(st *stats) {
	s.mu.Lock()
	s.stats = append(s.stats, st)
	s.mu.Unlock()
}
