package jpegstream

import (
	"math/rand/v2"
	"testing"
)

// TestCountedScans: scans counted (bandCounter, countRefine) give the
// symbols and bits that writing them gives, for blocks sparse and dense,
// long runs of ended blocks and full buffers of correction bits.
func TestCountedScans(t *testing.T) {
	rng := rand.New(rand.NewPCG(91, 92))
	for _, cuts := range [][]int{{8}, {2, 5, 8, 12, 18}, {1, 62}} {
		for al := range 4 {
			for _, refine := range []bool{false, true} {
				if refine && len(cuts) > 1 {
					continue
				}
				got := &progScan{gather: true, ss: 1, se: 63, al: al}
				want := []*progScan{{gather: true, ss: 1, se: 63, al: al, comps: []int{1}}}
				bands := newBandCounter(nil, 1, al, cuts...)
				gots := []*progScan{bands.all}
				if !refine {
					for i, s := range cuts {
						want = append(want,
							&progScan{gather: true, ss: 1, se: s, al: al, comps: []int{1}},
							&progScan{gather: true, ss: s + 1, se: 63, al: al, comps: []int{1}})
						gots = append(gots, bands.lo[i], bands.hi[i])
					}
				}
				w := make([]byte, blockBytes)
				for n := range 70000 {
					clear(w)
					last, few := 0, 1+n/7000*3
					if n > 35000 {
						few = 1 // all but empty: runs of ended blocks
						if rng.IntN(40000) != 0 {
							few = 0
						}
					}
					if n%7000 < 300 {
						few = 63 // correction bits by the hundred
					}
					for range few {
						k, v := 1+rng.IntN(63), int16(rng.IntN(1<<(1+rng.IntN(7))))
						if rng.IntN(2) == 0 {
							v = -v
						}
						w[2*k], w[2*k+1] = byte(v), byte(uint16(v)>>8)
					}
					for k := 1; k < 64; k++ {
						if coefAt(w, k) != 0 {
							last = k
						}
					}
					if !refine {
						bands.block(w, last)
						for _, s := range want {
							s.acFirst(1, w, last)
						}
						continue
					}
					got.countRefine(1, w, last)
					want[0].writeRefine(1, w, last)
					if got.eobRun != want[0].eobRun || got.be != want[0].be || got.extra != want[0].extra {
						t.Fatalf("al %d, refinement, block %d: run %d, %d correction bits, %d bits; want %d, %d, %d", al, n, got.eobRun, got.be, got.extra, want[0].eobRun, want[0].be, want[0].extra)
					}
				}
				if refine {
					if got.freq != want[0].freq {
						t.Fatalf("al %d, refinement: other symbols", al)
					}
					continue
				}
				bands.finish()
				for i, s := range want {
					s.finish()
					if gots[i].freq != s.freq || gots[i].extra != s.extra || s.ss != gots[i].ss || s.se != gots[i].se {
						t.Fatalf("cuts %v, al %d, band %d-%d: other symbols or bits (%d, want %d)", cuts, al, s.ss, s.se, gots[i].extra, s.extra)
					}
				}
			}
		}
	}
}
