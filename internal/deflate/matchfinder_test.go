package deflate

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestAdvanceSame: where eight bytes can be read past a match, the matches
// found and the trees left are those of the loop a byte at a time, which
// is used where the data ends sooner.
func TestAdvanceSame(t *testing.T) {
	rng := rand.New(rand.NewPCG(71, 72))
	s := samples()
	long := 0
	for name, d := range map[string][]byte{
		"photo": residuals(60<<10, 5), "rows": s["rows"], "text": s["text"], "zeros": make([]byte, 3000), "mixed": s["mixed"],
	} {
		d = d[:min(len(d), 60<<10)]
		for _, c := range []struct{ nice, depth int }{{maxMatch, 100}, {75, 35}, {10, 12}, {maxMatch, 1}} {
			var mfs [2]btMatchfinder
			var nhs [2][2]uint32
			for k := range mfs {
				mfs[k].init()
			}
			base := 0
			for p := 0; p+maxMatch+8 <= len(d); p++ {
				if p-base == windowSize {
					for k := range mfs {
						mfs[k].slide()
					}
					base += windowSize
				}
				maxLen := maxMatch
				if rng.IntN(4) == 0 {
					maxLen = mfRequiredBytes + rng.IntN(maxMatch-mfRequiredBytes)
				}
				record := rng.IntN(5) > 0
				var got [2][]lzMatch
				for k := range mfs {
					in := d[:p+maxLen+8]
					if k == 1 {
						in = d[:p+maxLen]
					}
					got[k] = mfs[k].advance(in, base, p-base, maxLen, min(c.nice, maxLen), c.depth, &nhs[k], nil, record)
				}
				if !slices.Equal(got[0], got[1]) {
					t.Fatalf("%s (nice %d, depth %d), position %d: matches %v, want %v", name, c.nice, c.depth, p, got[0], got[1])
				}
				if n := len(got[0]); n > 0 && got[0][n-1].length > 11 {
					long++
				}
				if p%997 == 0 && mfs[0] != mfs[1] {
					t.Fatalf("%s (nice %d, depth %d), position %d: other trees", name, c.nice, c.depth, p)
				}
			}
			if mfs[0] != mfs[1] || nhs[0] != nhs[1] {
				t.Fatalf("%s (nice %d, depth %d): other trees at the end", name, c.nice, c.depth)
			}
		}
	}
	if long < 1000 {
		t.Fatalf("%d long matches: too few to tell", long)
	}
}
