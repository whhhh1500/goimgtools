package zopfli

import "math"

// relaxTables are the parts of a match's cost under the cost model of a run
// of the optimal parse: each length's extra bits and the cost of its symbol,
// and each distance symbol's; and room for relaxSIMD to set out those of the
// distance of each length in, with four more (relax_amd64.s knows where each
// starts).
type relaxTables struct {
	lenBits  [maxMatch + 1]float64
	lenCost  [maxMatch + 1]float64
	distBits [32]float64
	distCost [32]float64
	atBits   [maxMatch + 5]float64
	atCost   [maxMatch + 5]float64
}

// set takes the costs of stats.
func (t *relaxTables) set(stats *symbolStats) {
	for k := minMatch; k <= maxMatch; k++ {
		t.lenBits[k], t.lenCost[k] = float64(lengthExtraBits(k)), stats.llSymbols[lengthSymbol(k)]
	}
	for s, d := range dSymbolStarts {
		t.distBits[s], t.distCost[s] = float64(distExtraBits(d)), stats.dSymbols[s]
	}
}

// relax takes the matches of a position, of every length from 3 to kEnd,
// where they are a cheaper way to the byte they end at than the one known:
// seg are the lengths as the cache keeps them (for each, the distance of the
// lengths up to it), cost the cost so far, minCost the least any match
// leads to, and costs and lengths those of the positions from this one on.
func (t *relaxTables) relax(seg []byte, costs []uint32, lengths []uint16, kEnd int, minCost, cost float64) {
	if useSIMD && kEnd >= 6 {
		_, _, _ = costs[kEnd], lengths[kEnd], t.lenBits[kEnd]
		relaxSIMD(t, &seg[0], &costs[0], &lengths[0], kEnd, minCost, cost)
		return
	}
	t.relaxGo(seg, costs, lengths, kEnd, minCost, cost)
}

func (t *relaxTables) relaxGo(seg []byte, costs []uint32, lengths []uint16, kEnd int, minCost, cost float64) {
	k := 3
	for e := 0; e < len(seg) && k <= kEnd; e += 3 {
		hi := min(int(seg[e])+3, kEnd)
		s := distSymbol(int(seg[e+1]) | int(seg[e+2])<<8)
		dBits, dCost := t.distBits[s], t.distCost[s]
		for ; k <= hi; k++ {
			ck := float64(math.Float32frombits(costs[k]))
			if ck <= minCost {
				continue
			}
			// As stats.cost adds them (the bits are whole numbers: their
			// sum is the same either way), then the cost so far.
			if c := t.lenBits[k] + dBits + t.lenCost[k] + dCost + cost; c < ck {
				costs[k] = math.Float32bits(float32(c))
				lengths[k] = uint16(k)
			}
		}
	}
}
