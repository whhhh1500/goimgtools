package zopfli

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"unsafe"
)

// TestRelaxSame: the vector code leaves the costs and lengths the Go code
// does, for any segments, where the lengths are cut short too, and touches
// nothing else.
func TestRelaxSame(t *testing.T) {
	var tab relaxTables
	if unsafe.Offsetof(tab.lenCost) != 2072 || unsafe.Offsetof(tab.distBits) != 4144 || unsafe.Offsetof(tab.distCost) != 4400 ||
		unsafe.Offsetof(tab.atBits) != 4656 || unsafe.Offsetof(tab.atCost) != 6760 {
		t.Fatal("the tables are not where relax_amd64.s takes them to be")
	}
	if !useSIMD {
		t.Skip("no assembly")
	}
	rng := rand.New(rand.NewPCG(81, 82))
	taken := 0
	for round := range 60000 {
		if round%50 == 0 {
			var st symbolStats
			for i := range st.llSymbols {
				st.llSymbols[i] = 20 * rng.Float64()
			}
			for i := range st.dSymbols {
				st.dSymbols[i] = 15 * rng.Float64()
				if round%100 == 0 {
					st.dSymbols[i] = float64(rng.IntN(16)) // as from code lengths: many ties
				}
			}
			tab.set(&st)
		}
		var seg []byte
		for l := 2; l < maxMatch && (len(seg) == 0 || rng.IntN(12) > 0); {
			l = min(maxMatch, l+1+rng.IntN(1+rng.IntN(1+[3]int{3, 20, 200}[round%3])))
			d := 1 + rng.IntN(1<<(1+rng.IntN(15)))
			if rng.IntN(5) == 0 {
				d = 1 + rng.IntN(6)
			}
			d = min(d, 32767)
			seg = append(seg, byte(l-3), byte(d), byte(d>>8))
		}
		leng := int(seg[len(seg)-3]) + 3
		kEnd := leng
		if rng.IntN(3) == 0 {
			kEnd = 3 + rng.IntN(leng-2)
		}
		if kEnd < 6 {
			continue
		}
		cost := float64(float32(1e5 * rng.Float64()))
		costs := make([]uint32, kEnd+1+8)
		for i := range costs {
			costs[i] = math.Float32bits(float32(cost + 60*rng.Float64()))
			if rng.IntN(4) == 0 {
				costs[i] = math.Float32bits(largeFloat)
			}
		}
		lengths := make([]uint16, len(costs))
		for i := range lengths {
			lengths[i] = uint16(rng.Uint32())
		}
		wantCosts, wantLengths := slices.Clone(costs), slices.Clone(lengths)
		minCost := cost + 20*rng.Float64()
		tab.relaxGo(seg, wantCosts, wantLengths, kEnd, minCost, cost)
		relaxSIMD(&tab, &seg[0], &costs[0], &lengths[0], kEnd, minCost, cost)
		if !slices.Equal(costs, wantCosts) || !slices.Equal(lengths, wantLengths) {
			t.Fatalf("round %d (lengths to %d of %d, %d segments): other costs or lengths", round, kEnd, leng, len(seg)/3)
		}
		if kEnd == maxMatch {
			taken++
		}
	}
	if taken < 100 {
		t.Fatalf("%d matches of the greatest length: too few to tell", taken)
	}
}
