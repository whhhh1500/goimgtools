package vp8lenc

import (
	"bytes"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// oneByOne hides the type of a sink from walker.run, which then gives it
// its symbols one at a time.
type oneByOne struct{ symSink }

// TestLiteralRuns: runs of literals taken whole give the counts, lists,
// groups and bits, and leave the walker's cache and ring, as pixels taken
// one at a time do, with and without a colour cache, across the ends of
// rows and blocks.
func TestLiteralRuns(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 18))
	for _, c := range []struct {
		w, h             int
		hbits, cacheBits uint
		spread           int
	}{{300, 90, 2, 0, 256}, {301, 90, 5, 10, 40}, {17, 200, 3, 4, 6}, {1, 300, 2, 7, 9}, {640, 300, 9, 1, 2}} {
		var toks []byte
		for pos := 0; pos < c.w*c.h; {
			left := c.w*c.h - pos
			if k := 1 + r.IntN(60); pos > 0 && r.IntN(3) == 0 && k <= left {
				d := 1 + r.IntN(min(pos, 900))
				toks = append(toks, 0, byte(k-1), 0, byte(d), byte(d>>8), 0, 0)
				pos += k
				continue
			}
			k := min(1+r.IntN(255), left)
			toks = append(toks, byte(k))
			for range 4 * k {
				toks = append(toks, byte(r.IntN(c.spread)))
			}
			pos += k
		}
		st := func() *walker {
			w := &walker{width: c.w, cacheBits: c.cacheBits, ring: make([]uint32, 1024), ringMask: 1023}
			if c.cacheBits != 0 {
				w.cache = make([]uint32, 1<<c.cacheBits)
			}
			return w
		}
		var ws [2]*walker
		var gs [2]*grouper
		var out [2]bytes.Buffer
		for i := range ws {
			ws[i] = st()
			gs[i] = newGrouper(c.w, c.h, c.hbits, c.cacheBits, 6, false, &grouperScratch{mem: new(store)}, true, int64(4*c.w*c.h))
			var sink symSink = gs[i]
			if i == 1 {
				sink = oneByOne{sink}
			}
			if err := ws[i].run(&memReader{toks}, int64(len(toks)), sink); err != nil {
				t.Fatal(err)
			}
			gs[i].endReplay()
		}
		if !reflect.DeepEqual(ws[0], ws[1]) {
			t.Fatalf("%+v: the walkers differ", c)
		}
		if !reflect.DeepEqual(gs[0].assign, gs[1].assign) || !reflect.DeepEqual(gs[0].blks, gs[1].blks) {
			t.Fatalf("%+v: the blocks or their groups differ", c)
		}
		// And written, with codes made of the groups' counts.
		sets := gs[0].result()
		for i := range ws {
			var codes []*codeSet
			for _, h := range sets {
				cs, _ := h.build()
				codes = append(codes, cs)
			}
			em := &emitter{bw: &bitWriter{w: &out[i]}, groups: codes, assign: gs[0].assign, hbits: c.hbits, tw: gs[0].tw}
			var sink symSink = em
			if i == 1 {
				sink = oneByOne{em}
			}
			if err := st().run(&memReader{toks}, int64(len(toks)), sink); err != nil {
				t.Fatal(err)
			}
			if err := em.bw.finish(); err != nil {
				t.Fatal(err)
			}
		}
		if out[0].Len() == 0 || !bytes.Equal(out[0].Bytes(), out[1].Bytes()) {
			t.Fatalf("%+v: %d bytes and %d differ", c, out[0].Len(), out[1].Len())
		}
	}
}

// TestCacheCounts: the hits of every colour cache are those of a cache
// simulated on its own.
func TestCacheCounts(t *testing.T) {
	r := rand.New(rand.NewPCG(19, 20))
	for i, bits := range [][]uint{{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, {4, 7, 10}, {10}, {1, 2, 3, 4, 5, 6, 7, 8, 9, 10}} {
		spread := []int{2, 5, 3, 256}[i]
		all := newStats(bits)
		var one []*stats
		for _, b := range bits {
			one = append(one, newStats([]uint{b}))
		}
		px := make([]uint32, 20000)
		for i := range px {
			px[i] = uint32(r.IntN(spread))<<16 | uint32(r.IntN(spread))<<8 | uint32(r.IntN(spread))
		}
		for i := 0; i < len(px); {
			if k := 1 + r.IntN(9); r.IntN(4) == 0 && i+k <= len(px) {
				all.addCopy(k, 1, px[i:i+k])
				for _, s := range one {
					s.addCopy(k, 1, px[i:i+k])
				}
				i += k
				continue
			}
			all.addLit(px[i])
			for _, s := range one {
				s.addLit(px[i])
			}
			i++
		}
		for i, s := range one {
			a, c := all.cands[i], s.cands[0]
			if a.bits != c.bits || a.shift != c.shift || !slices.Equal(a.tab, c.tab) || !slices.Equal(a.hit, c.hit) || all.hits(i) != s.hits(0) {
				t.Errorf("spread %d: the cache of %d bits differs", spread, bits[i])
			}
		}
	}
}
