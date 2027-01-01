package pipeline

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
)

// ErrMemoryLimit reports that an operation would need more working memory than
// the configured limit allows (for example an extremely wide image whose
// minimum row buffers alone exceed the limit).
var ErrMemoryLimit = errors.New("goimgtools: memory limit exceeded")

// DefaultMemoryLimit is the per-pipeline working-memory budget used when the
// caller does not set one.
const DefaultMemoryLimit = 64 << 20

// Budget accounts for the large buffers a pipeline allocates. It is not a
// hard cap on the Go heap: small bookkeeping allocations are not tracked. It
// is what decides when data goes to disk instead of memory.
//
// A stage reserves before it allocates and releases when it frees:
//
//	need := int64(width) * 4 * int64(rows)
//	if err := env.Budget.Reserve(need, "my strip"); err != nil {
//		return nil, err // wraps ErrMemoryLimit
//	}
//	buf := make([]uint8, need)
//	...
//	env.Budget.Release(need) // in Close
//
// A Budget may be used from several goroutines.
type Budget struct {
	mu          sync.Mutex
	limit, used int64
	peak        int64
	later       int64 // what LeaveFree asked for
}

// NewBudget returns a budget of limit bytes; limit <= 0 means the default.
func NewBudget(limit int64) *Budget {
	if limit <= 0 {
		limit = DefaultMemoryLimit
	}
	return &Budget{limit: limit}
}

// Limit is the size of the budget in bytes.
func (b *Budget) Limit() int64 { return b.limit }

// Peak is the largest amount reserved at any one time.
func (b *Budget) Peak() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.peak
}

// Used is the amount currently reserved.
func (b *Budget) Used() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// LeaveFree says that n bytes will be needed later for buffers that are
// required (an encoder's, which reserves them after the operations before it
// took theirs). What can be done without (TryReserve, TryReserveWork, and
// who asks Spare) leaves them free; Reserve takes no notice.
func (b *Budget) LeaveFree(n int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.later = max(0, n)
}

// Spare is what can be reserved for buffers that can be done without: the
// limit less what is in use and what is to be left free, 0 at the least.
func (b *Budget) Spare() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return max(0, b.limit-b.used-b.later)
}

// Reserve reserves n bytes for a buffer that is required to make progress.
func (b *Budget) Reserve(n int64, what string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n < 0 || b.used+n > b.limit {
		return fmt.Errorf("%w: %s needs %d bytes, %d of %d already in use",
			ErrMemoryLimit, what, n, b.used, b.limit)
	}
	b.used += n
	b.peak = max(b.peak, b.used)
	return nil
}

// StagingShare is the part of the limit up to which memory is reserved for
// what can be done without, 1/8: TryReserveWork goes that far. TryReserve
// stops earlier (see there).
const StagingShare = 8

// stagedShare is the part of the limit that data which could also be in a
// temporary file may take up in memory: 1/32.
//
// It is small on purpose. Staging on disk costs little (measured on 12 to
// 24 megapixel images: nothing for an interlaced GIF, 20% more time for a
// progressive JPEG, 0.1s for a rotation), while what is staged in memory
// counts twice in the peak, since the heap grows to twice what is in use.
// (Measured over 166 operations on images of 12 to 24 megapixels and on
// animations, against one eighth: 20 of them peak 2 to 10MB lower, in the
// same time. Against one sixteenth, images of 1000x667 turned, flipped or
// fitted to a size peak 2 to 4MB lower, also in the same time.) What only
// saves time has TryReserveWork instead: held to this share a blind
// watermark takes 5 times as long and a progressive JPEG twice. Images whose
// staged data is small (half a megapixel of RGBA at the default limit) never
// touch the disk.
const stagedShare = 32

// TryReserve reserves n bytes for data that may be staged in memory but
// does not have to be, only while everything reserved stays within 1/32 of
// the limit; callers use a temporary file when it returns false.
func (b *Budget) TryReserve(n int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n < 0 || b.used+n > min(b.limit/stagedShare, b.limit-b.later) {
		return false
	}
	b.used += n
	b.peak = max(b.peak, b.used)
	return true
}

// TryReserveWork reserves n bytes for data that is kept in memory to save
// time and would be of no use in a file (results kept for the next rows,
// what helpers work in), only while everything reserved stays within
// 1/StagingShare of the limit; callers do without it when it returns false.
func (b *Budget) TryReserveWork(n int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if n < 0 || b.used+n > min(b.limit/StagingShare, b.limit-b.later) {
		return false
	}
	b.used += n
	b.peak = max(b.peak, b.used)
	return true
}

// Release returns n previously reserved bytes.
func (b *Budget) Release(n int64) {
	b.mu.Lock()
	b.used -= n
	b.mu.Unlock()
}

// Env is the shared context of one pipeline: its budget, temp directory
// and the helpers its stages may share their work with (SetHelpers).
type Env struct {
	Budget  *Budget
	TempDir string
	helpers *helperSet
	// The write buffer of the last Spill closed that was on disk, for the
	// next: the frames of an animation each have several.
	spare *atomic.Pointer[bufio.Writer]
	ctx   context.Context // nil: the run is never cancelled
	// restart, when set, says how the source the run starts from is made
	// again (see SetRestart). Behind a pointer: an Env stays comparable.
	restart *restart
}

// restart makes the source root again from its start.
type restart struct {
	root  Source
	again func() (Source, error)
}

// SetRestart says that root, the source the operations of the run are put
// on, can be had again from its first strip by calling again (an image
// decoded from a file or from memory, which can be decoded once more). An
// operation that has to see the whole image before it can make any of it
// then reads root twice (ReadTwice) instead of keeping a copy of it in
// working storage. again is called at most once; nil takes the offer back.
func (e *Env) SetRestart(root Source, again func() (Source, error)) {
	if again == nil {
		e.restart = nil
		return
	}
	e.restart = &restart{root: root, again: again}
}

// SetContext makes the run end when ctx is cancelled or its deadline passes
// (nil: never): from then on Err, and with it every use of the working
// storage (Spill, Scratch), returns the context's error. It is called
// before the stages of the run are built.
func (e *Env) SetContext(ctx context.Context) { e.ctx = ctx }

// Context is what SetContext set, nil for none.
func (e *Env) Context() context.Context { return e.ctx }

// Err is the error of the run's context once that is done, else nil. A stage
// or a Codec that works for long between reading its source and writing its
// result asks it now and then, and returns the error.
func (e *Env) Err() error {
	if e == nil || e.ctx == nil {
		return nil
	}
	return e.ctx.Err()
}

// NewEnv builds an Env; zero values mean defaults.
func NewEnv(limit int64, tempDir string) *Env {
	if tempDir == "" {
		tempDir = os.TempDir()
	}
	return &Env{Budget: NewBudget(limit), TempDir: tempDir, helpers: new(helperSet), spare: new(atomic.Pointer[bufio.Writer])}
}

// Sub is an Env for a part of the run that keeps a budget of its own, of
// limit bytes (0: the default): it has e's temp directory and context, and
// shares e's helpers, so that no more of them are busy at a time than e
// allows.
func (e *Env) Sub(limit int64) *Env {
	return &Env{Budget: NewBudget(limit), TempDir: e.TempDir, helpers: e.helpers, spare: e.spare, ctx: e.ctx}
}
