// Package picstore keeps the picture of an animation, or another thing that
// is written and read a row at a time.
package picstore

import (
	"sync"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// windowBytes is the part of a store on disk that is held in memory.
const windowBytes = 64 << 10

// Store is a pipeline.Scratch for rows. One in memory is that and no more.
// One in a temporary file (any beyond 1/64 of the limit) goes there through a window, so that rows written
// or read one after another take one call to the system for some twenty of
// them, not one each. It may be read by several goroutines at once.
type Store struct {
	sc       *pipeline.Scratch
	windowed bool // there is a window
	// win is what the store holds from at on, and is newer than the file
	// where lo < hi: from lo to hi.
	mu       sync.Mutex
	win      []byte // up to windowBytes
	at       int64
	lo, hi   int
	env      *pipeline.Env
	reserved int64
}

// New returns a store of size bytes, all zero.
func New(env *pipeline.Env, size int64) (*Store, error) {
	// Through the window a file takes hardly more time than memory, and what
	// is in memory counts twice in the peak (see pipeline.StagingShare):
	// with the pictures of 768x512 on disk the animations written peak 2 to
	// 6MB lower, in 0 to 3% more time.
	open := pipeline.NewScratch
	if size > env.Budget.Limit()/64 {
		open = pipeline.NewDiskScratch
	}
	sc, err := open(env, size)
	if err != nil {
		return nil, err
	}
	s := &Store{sc: sc, env: env}
	// Only where there is ample room: it saves time, nothing else, and what
	// a small limit just has room for is not to fail for it.
	if sc.OnDisk() && env.Budget.Limit() >= 8<<20 && env.Budget.TryReserveWork(windowBytes) {
		s.reserved, s.windowed = windowBytes, true
		s.win = make([]byte, 0, windowBytes)
	}
	return s, nil
}

// ReadAt fills p from offset off; the range must lie inside the store.
func (s *Store) ReadAt(p []byte, off int64) (int, error) {
	if !s.windowed {
		return s.sc.ReadAt(p, off)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := off - s.at; i >= 0 && i+int64(len(p)) <= int64(len(s.win)) {
		return copy(p, s.win[i:]), nil
	}
	if err := s.flush(); err != nil {
		return 0, err
	}
	n := min(windowBytes, s.sc.Size()-off)
	if off < 0 || int64(len(p)) > n || len(p) > windowBytes/2 {
		return s.sc.ReadAt(p, off)
	}
	s.win = s.win[:0] // nothing, should the read fail
	if _, err := s.sc.ReadAt(s.win[:n], off); err != nil {
		return 0, err
	}
	s.win, s.at = s.win[:n], off
	return copy(p, s.win), nil
}

// WriteAt writes p at offset off; the range must lie inside the store.
func (s *Store) WriteAt(p []byte, off int64) (int, error) {
	if !s.windowed {
		return s.sc.WriteAt(p, off)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i := off - s.at
	if i < 0 || i > int64(len(s.win)) || i+int64(len(p)) > windowBytes {
		if err := s.flush(); err != nil {
			return 0, err
		}
		s.win, s.at, i = s.win[:0], off, 0
	}
	if off < 0 || off+int64(len(p)) > s.sc.Size() || len(p) > windowBytes/2 {
		// (The window holds nothing of it: it is empty, or this is an
		// error.)
		if err := s.flush(); err != nil {
			return 0, err
		}
		s.win = s.win[:0]
		return s.sc.WriteAt(p, off)
	}
	from, to := int(i), int(i)+len(p)
	s.win = s.win[:max(len(s.win), to)]
	copy(s.win[from:], p)
	if s.lo == s.hi {
		s.lo, s.hi = from, to
	} else {
		s.lo, s.hi = min(s.lo, from), max(s.hi, to)
	}
	return len(p), nil
}

// flush writes to the file what is newer in the window.
func (s *Store) flush() error {
	lo, hi := s.lo, s.hi
	if lo == hi {
		return nil
	}
	s.lo, s.hi = 0, 0
	_, err := s.sc.WriteAt(s.win[lo:hi], s.at+int64(lo))
	return err
}

// Close frees the memory and deletes the temporary file, if any. What the
// window holds is not written: nothing can read it any more.
func (s *Store) Close() error {
	s.env.Budget.Release(s.reserved)
	s.reserved, s.win, s.lo, s.hi = 0, nil, 0, 0
	return s.sc.Close()
}
