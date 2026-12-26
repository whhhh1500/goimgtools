package zopfli

import (
	"encoding/binary"
	"math/bits"
)

// blockState is what the parse of a block of data shares (lz77.c): its
// range and the longest match cache, if any.
type blockState struct {
	opts       *Options
	blockStart int
	blockEnd   int
	lmc        *matchCache
}

// blockState starts the parse of data[start:end], with the worker's
// longest match cache, emptied, when addLMC is set.
func (w *worker) blockState(opts *Options, start, end int, addLMC bool) *blockState {
	s := &blockState{opts: opts, blockStart: start, blockEnd: end}
	if addLMC {
		w.lmc.init(end - start)
		s.lmc = &w.lmc
	}
	return s
}

// lengthScore is the greedy parse's heuristic worth of a match.
func lengthScore(length, distance int) int {
	if distance > 1024 {
		return length - 1
	}
	return length
}

func (s *blockState) tryFromCache(pos int, limit *int, sublen []uint16) (dist, length uint16, ok bool) {
	if s.lmc == nil {
		return 0, 0, false
	}
	lp := pos - s.blockStart
	available := s.lmc.length[lp] == 0 || s.lmc.dist[lp] != 0
	limitOK := available && (*limit == maxMatch || int(s.lmc.length[lp]) <= *limit ||
		(sublen != nil && s.lmc.maxCachedSublen(lp) >= *limit))
	if limitOK && available {
		if sublen == nil || int(s.lmc.length[lp]) <= s.lmc.maxCachedSublen(lp) {
			length = s.lmc.length[lp]
			if int(length) > *limit {
				length = uint16(*limit)
			}
			if sublen != nil {
				s.lmc.cacheToSublen(lp, int(length), sublen)
				dist = sublen[length]
			} else {
				dist = s.lmc.dist[lp]
			}
			return dist, length, true
		}
		*limit = int(s.lmc.length[lp])
	}
	if available && sublen == nil && *limit >= minMatch && *limit < int(s.lmc.length[lp]) && s.lmc.at[lp] != 0 {
		// A match shorter than the longest (as the path takes it): the
		// first one at least that long, which a search up to that length
		// would find. (Zopfli searches.)
		return s.lmc.distFor(lp, *limit), uint16(*limit), true
	}
	return 0, 0, false
}

func (s *blockState) storeInCache(pos int, full bool, sublen []uint16, dist, length uint16) {
	if s.lmc == nil {
		return
	}
	lp := pos - s.blockStart
	available := s.lmc.length[lp] == 0 || s.lmc.dist[lp] != 0
	if full && sublen != nil && !available {
		if length < minMatch {
			s.lmc.dist[lp], s.lmc.length[lp] = 0, 0
		} else {
			s.lmc.dist[lp], s.lmc.length[lp] = dist, length
		}
		s.lmc.sublenToCache(sublen, lp, int(length))
	}
}

// findLongestMatch finds the longest match at pos (data ends at size), up
// to limit, and with sublen the distance of the shortest match of every
// length.
func (s *blockState) findLongestMatch(h *hash, data []byte, pos, size, limit int, sublen []uint16) (dist, length uint16) {
	hpos := uint16(pos & windowMask)
	if d, l, ok := s.tryFromCache(pos, &limit, sublen); ok {
		return d, l
	}
	if size-pos < minMatch {
		return 0, 0
	}
	// A search for every length is cached even where the block's end cuts
	// it short (Zopfli searches those again each time): a block's searches
	// all end at its end, and give the same each time.
	full := limit == maxMatch
	if pos+limit > size {
		limit = size - pos
	}
	bestDist, bestLength := uint16(0), uint16(1)
	chainCounter := maxChainHits

	hhead, hprev, hval := h.head, h.prev, h.val
	pp := uint16(hhead[hval])
	p := hprev[pp]
	d := uint32(pp-p) & windowMask
	if p == pp {
		d = windowSize
	}
	usingSecond := false
	same := h.same[hpos]
	// A longer match agrees at the byte after the best so far and the three
	// before it. Zopfli looks at that one byte, which is the same by chance
	// too often for the processor to guess, and then compares the matches,
	// a byte at a time after the run of the same byte they start with.
	var end []byte // of data, up to the byte after the best so far
	var want uint32
	for d < windowSize {
		match := pos - int(d)
		var longer bool
		if bestLength >= 3 {
			longer = binary.LittleEndian.Uint32(end[len(end)-4-int(d):]) == want
		} else {
			longer = data[pos+int(bestLength)] == data[match+int(bestLength)]
		}
		if longer {
			if cur := uint16(agree(data, pos, match, limit)); cur > bestLength {
				if sublen != nil {
					for j := bestLength + 1; j <= cur; j++ {
						sublen[j] = uint16(d)
					}
				}
				bestDist, bestLength = uint16(d), cur
				if int(cur) >= limit {
					break
				}
				if cur >= 3 {
					end = data[:pos+int(cur)+1]
					want = binary.LittleEndian.Uint32(end[len(end)-4:])
				}
			}
		}
		if !usingSecond && bestLength >= same && h.val2 == int32(h.hashVal2[p]) {
			usingSecond = true
			hprev = h.prev2
		}
		pp = p
		p = hprev[p]
		if p == pp {
			break
		}
		d += uint32(pp-p) & windowMask
		chainCounter--
		if chainCounter <= 0 {
			break
		}
	}
	s.storeInCache(pos, full, sublen, bestDist, bestLength)
	return bestDist, bestLength
}

// agree returns how far, up to limit, data[p:] and data[m:] agree, m before
// p.
func agree(data []byte, p, m, limit int) int {
	a, b := data[p:p+limit], data[m:m+limit]
	l := 0
	for ; l+8 <= len(a) && l+8 <= len(b); l += 8 {
		if x := binary.LittleEndian.Uint64(a[l:]) ^ binary.LittleEndian.Uint64(b[l:]); x != 0 {
			return l + bits.TrailingZeros64(x)>>3
		}
	}
	for l < len(a) && l < len(b) && a[l] == b[l] {
		l++
	}
	return l
}

// greedy makes a lazy-matching LZ77 parse of data[inStart:inEnd] into
// store, data before inStart (32KB of it at most) being the history.
func (s *blockState) greedy(data []byte, inStart, inEnd int, store parseSink, h *hash) {
	if inStart == inEnd {
		return
	}
	windowStart := 0
	if inStart > windowSize {
		windowStart = inStart - windowSize
	}
	var dummy [259]uint16
	h.reset()
	h.warmup(data, windowStart, inEnd)
	for i := windowStart; i < inStart; i++ {
		h.update(data, i, inEnd)
	}
	prevLength, prevMatch := 0, 0
	matchAvailable := false
	for i := inStart; i < inEnd; i++ {
		h.update(data, i, inEnd)
		dist, leng := s.findLongestMatch(h, data, i, inEnd, maxMatch, dummy[:])
		score := lengthScore(int(leng), int(dist))
		prevScore := lengthScore(prevLength, prevMatch)
		if matchAvailable {
			matchAvailable = false
			if score > prevScore+1 {
				store.add(uint16(data[i-1]), 0, i-1)
				if score >= minMatch && leng < maxMatch {
					matchAvailable = true
					prevLength, prevMatch = int(leng), int(dist)
					continue
				}
			} else {
				leng, dist = uint16(prevLength), uint16(prevMatch)
				store.add(leng, dist, i-1)
				for j := 2; j < int(leng); j++ {
					i++
					h.update(data, i, inEnd)
				}
				continue
			}
		} else if score >= minMatch && leng < maxMatch {
			matchAvailable = true
			prevLength, prevMatch = int(leng), int(dist)
			continue
		}
		if score >= minMatch {
			store.add(leng, dist, i)
		} else {
			leng = 1
			store.add(uint16(data[i]), 0, i)
		}
		for j := 1; j < int(leng); j++ {
			i++
			h.update(data, i, inEnd)
		}
	}
}
