package jpegstream

import (
	"math/rand/v2"
	"testing"
)

// TestCountedScans: a scan counted (countFirst, countRefine) gives the
// symbols, bits and pending run that writing it gives, for blocks sparse
// and dense, long runs of ended blocks and full buffers of correction bits.
func TestCountedScans(t *testing.T) {
	rng := rand.New(rand.NewPCG(91, 92))
	for _, band := range [][2]int{{1, 63}, {1, 8}, {9, 63}, {3, 63}, {1, 2}} {
		for al := range 4 {
			for _, refine := range []bool{false, true} {
				got := &progScan{gather: true, ss: band[0], se: band[1], al: al}
				want := &progScan{gather: true, ss: band[0], se: band[1], al: al}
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
					if refine {
						got.countRefine(1, w, last)
						want.writeRefine(1, w, last)
					} else {
						got.countFirst(1, w, last)
						want.writeFirst(1, w, last)
					}
					if got.eobRun != want.eobRun || got.be != want.be || got.extra != want.extra {
						t.Fatalf("band %v, al %d, refine %v, block %d: run %d, %d correction bits, %d bits; want %d, %d, %d", band, al, refine, n, got.eobRun, got.be, got.extra, want.eobRun, want.be, want.extra)
					}
				}
				if got.freq != want.freq {
					t.Fatalf("band %v, al %d, refine %v: other symbols", band, al, refine)
				}
			}
		}
	}
}
