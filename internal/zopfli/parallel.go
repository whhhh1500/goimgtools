package zopfli

import (
	"sync"
	"unsafe"
)

// A worker makes the optimal parse of a part of the data: it has hash
// chains of its own, and the room of the part in the Compressor's arena for
// the longest match cache and the squeezer's arrays (see bind).
type worker struct {
	h     *hash
	lmc   matchCache
	q     squeezer
	ultra bool // see Options.Ultra
}

// workerBytes is the memory of a worker beyond its room in the arena.
func workerBytes() int64 { return hashBytes + int64(unsafe.Sizeof(worker{})) }

// WorkerBytes is the memory a Compressor takes from its Workers for each
// part it parses on them at the same time (see SetWorkers).
func WorkerBytes() int64 { return workerBytes() }

func newWorker(ultra bool) *worker {
	h := newHash(windowSize)
	return &worker{h: h, q: squeezer{h: h}, ultra: ultra}
}

// arena is the memory of the optimal parses of the parts of a block of up
// to n bytes: the longest match cache, and the squeezer's arrays. Each part
// takes the room of its own bytes, so that the parts are parsed at the same
// time in the memory of one parse of the whole block (Zopfli's parse of a
// part takes memory for its bytes, one part after the other). A worker for
// another part takes only its hash chains (1MB), where it took as much as
// the part's bytes made 30 times, and a block's parts were parsed at the
// same time only as far as the memory limit had room for that.
type arena struct {
	length, dist []uint16
	at           []uint32
	sub          []byte
	lengths      []uint16
	costs        []uint32
	runAt        []int32
}

// arenaSlack is the parts of a block of n bytes, less one, that the arena
// has room for at the same time: a part takes an entry beyond its bytes in
// the squeezer's arrays, and in runAt. A block cut into more is parsed a
// part at a time, each in the room of the whole block.
func arenaSlack(n int) int { return n/1024 + 16 }

// arenaBytes is the memory of an arena for blocks of up to n bytes.
func arenaBytes(n int) int64 {
	k := int64(arenaSlack(n))
	return cacheBytes(n) + (int64(n)+1+k)*(2+4) + 4*(int64(n/maxMatch)+1+k)
}

func makeArena(n int) arena {
	k := arenaSlack(n)
	return arena{
		length: make([]uint16, n), dist: make([]uint16, n), at: make([]uint32, n), sub: make([]byte, subPerByte*n),
		lengths: make([]uint16, n+1+k), costs: make([]uint32, n+1+k), runAt: make([]int32, n/maxMatch+1+k),
	}
}

// bind gives w the room in a of part i of a block, of size bytes from start
// bytes into the block: its bytes' room in the cache, and in the squeezer's
// arrays from i entries further on (so that it follows the room of the
// parts before it, which takes an entry beyond their bytes each). The part
// takes room of no other as long as i is within arenaSlack; a part parsed
// on its own may take the room of the whole block, as part 0 from 0.
func (w *worker) bind(a *arena, i, start, size int) {
	end := start + size
	w.lmc = matchCache{length: a.length[start:end:end], dist: a.dist[start:end:end], at: a.at[start:end:end],
		sub: a.sub[subPerByte*start : subPerByte*end : subPerByte*end]}
	q := &w.q
	from, to := start+i, start+i+size+1
	q.lengths, q.costs = a.lengths[from:to:to], a.costs[from:to:to]
	r := start/maxMatch + i
	q.runAt = a.runAt[r : r : r+size/maxMatch+1]
	q.runsKnown = false
}

// Workers lends a Compressor more cores, and memory for them, to make the
// optimal parses of the parts of a block at the same time (Zopfli makes
// them one after the other). The output is the same.
type Workers interface {
	// Parallel calls fn(0) to fn(n-1), each once, at the same time on the
	// calling goroutine and on whatever helpers are free, as
	// pipeline.Env.Parallel does, and returns when they have all returned.
	Parallel(n int, fn func(i int))
	// Reserve takes n bytes from the memory limit, and tells whether it
	// could; Release gives them back.
	Reserve(n int64) bool
	Release(n int64)
}

// SetWorkers lends the Compressor w (nil: none, the parts one after the
// other). Release gives back the memory it took from w.
func (c *Compressor) SetWorkers(w Workers) { c.workers = w }

// takeWorker returns a worker: the Compressor's own if it is free, one kept
// from before, or a new one if the memory limit has room for it; nil if
// none.
func (c *Compressor) takeWorker() *worker {
	c.mu.Lock()
	if !c.ownBusy {
		c.ownBusy = true
		c.mu.Unlock()
		return c.own
	}
	if n := len(c.pool); n > 0 {
		w := c.pool[n-1]
		c.pool = c.pool[:n-1]
		c.mu.Unlock()
		return w
	}
	c.mu.Unlock()
	need := workerBytes()
	if !c.workers.Reserve(need) {
		return nil
	}
	c.mu.Lock()
	c.reserved += need
	c.mu.Unlock()
	return newWorker(c.opts.Ultra)
}

func (c *Compressor) giveWorker(w *worker) {
	c.mu.Lock()
	if w == c.own {
		c.ownBusy = false
	} else {
		c.pool = append(c.pool, w)
	}
	c.mu.Unlock()
}

// Release gives back the memory the Compressor took from its Workers.
func (c *Compressor) Release() {
	c.mu.Lock()
	n := c.reserved
	c.pool, c.reserved = nil, 0
	c.mu.Unlock()
	if n > 0 {
		c.workers.Release(n)
	}
}

// eachPart calls fn for each part of a block, of the lengths given, with a
// worker bound to the part's room in the arena: on the Workers, at the same
// time, each with a worker of its own; the parts left without one (when the
// memory limit has no room), and all of them without Workers, one after the
// other with the Compressor's own. The parts are bound to the same room
// either way (in the room of the whole block, one after the other, when
// there are more than the arena has room for at once), so that the cache
// has the same room for each.
func (c *Compressor) eachPart(lens []int, fn func(i int, w *worker)) {
	parted := len(lens)-1 <= arenaSlack(c.max)
	start := 0
	starts := make([]int, len(lens))
	for i, n := range lens {
		starts[i] = start
		start += n
	}
	bound := func(i int, w *worker) {
		if parted {
			w.bind(&c.arena, i, starts[i], lens[i])
		} else {
			w.bind(&c.arena, 0, 0, lens[i])
		}
		fn(i, w)
	}
	if c.workers == nil || len(lens) == 1 || !parted {
		for i := range lens {
			bound(i, c.own)
		}
		return
	}
	left := make([]bool, len(lens))
	c.workers.Parallel(len(lens), func(i int) {
		w := c.takeWorker()
		if w == nil {
			left[i] = true
			return
		}
		defer c.giveWorker(w)
		bound(i, w)
	})
	for i, l := range left {
		if l {
			bound(i, c.own)
		}
	}
}

// regionSink writes the items of a parse into a store's arrays from item
// at on: the parts of a block are parsed into regions of their own, as far
// apart as their first bytes (a part has no more items than bytes), and
// packed together after (see lz77Store.pack).
type regionSink struct {
	s     *lz77Store
	at, n int
}

func (r *regionSink) add(length, dist uint16, pos int) {
	i := r.at + r.n
	r.s.litlens[i], r.s.dists[i], r.s.pos[i] = length, dist, int32(pos)
	r.n++
}

// open lengthens the store's arrays to n items, for regions.
func (s *lz77Store) open(n int) {
	s.litlens, s.dists, s.pos = s.litlens[:n], s.dists[:n], s.pos[:n]
}

// pack moves the regions, of counts[i] items from item at[i] on, together
// in order, and makes the histograms.
func (s *lz77Store) pack(at, counts []int) {
	n := 0
	for i, k := range counts {
		copy(s.litlens[n:], s.litlens[at[i]:at[i]+k])
		copy(s.dists[n:], s.dists[at[i]:at[i]+k])
		copy(s.pos[n:], s.pos[at[i]:at[i]+k])
		n += k
	}
	s.litlens, s.dists, s.pos = s.litlens[:n], s.dists[:n], s.pos[:n]
	s.llCounts, s.dCounts = s.llCounts[:0], s.dCounts[:0]
	for i := 0; i < n; i++ {
		c := i / countsEvery
		if i%countsEvery == 0 {
			s.llCounts = nextCounts(s.llCounts, numLL)
			s.dCounts = nextCounts(s.dCounts, numD)
		}
		s.llCounts[numLL*c+s.llSymbol(i)]++
		if s.dists[i] != 0 {
			s.dCounts[numD*c+s.dSymbol(i)]++
		}
	}
}

// compressorSync is what a Compressor shares with the workers it lends.
type compressorSync struct {
	mu       sync.Mutex
	ownBusy  bool
	pool     []*worker
	reserved int64
}
