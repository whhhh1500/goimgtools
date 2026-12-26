package watermark

import "math"

// ranked fills out with the values of v, every step-th, that would be at
// the places at (ascending, len(out) of them) were those values sorted,
// numbers that are none first: by counting them by their leading bits,
// then those of the wanted ones by the next, in three passes, instead of
// sorting a copy.
func ranked(out, v []float32, step int, at []int) {
	// key orders the numbers as whole numbers.
	key := func(f float32) uint32 {
		if f != f {
			return 0
		}
		b := math.Float32bits(f)
		return b ^ (uint32(int32(b)>>31) | 1<<31)
	}
	// Eleven bits, eleven more, then ten. Each place wanted has the bits
	// known of it so far and its rank among the values that share them;
	// those with the same share a count.
	type place struct {
		bits uint32
		rank int
		of   int // the count it uses
	}
	places := make([]place, len(out))
	for i := range places {
		places[i].rank = at[i]
	}
	counts := make([][1 << 11]uint32, 1, len(out))
	for i := 0; i < len(v); i += step {
		counts[0][key(v[i])>>21]++
	}
	narrow := func(width int) {
		for i := range places {
			p := &places[i]
			c := &counts[p.of]
			b := 0
			for p.rank >= int(c[b]) {
				p.rank -= int(c[b])
				b++
			}
			p.bits = p.bits<<width | uint32(b)
		}
		counts = counts[:0]
		for i := range places {
			if i == 0 || places[i].bits != places[i-1].bits {
				counts = append(counts, [1 << 11]uint32{})
			}
			places[i].of = len(counts) - 1
		}
	}
	narrow(11)
	// first is, by the first eleven bits, one more than the first place
	// that has them.
	var first [1 << 11]uint8
	for i := len(places) - 1; i >= 0; i-- {
		first[places[i].bits] = uint8(i + 1)
	}
	for i := 0; i < len(v); i += step {
		if k := key(v[i]); first[k>>21] > 0 {
			counts[places[first[k>>21]-1].of][k>>10&(1<<11-1)]++
		}
	}
	narrow(11)
	for i := 0; i < len(v); i += step {
		k := key(v[i])
		for j := int(first[k>>21]) - 1; j >= 0 && j < len(places) && places[j].bits <= k>>10; j++ {
			if places[j].bits == k>>10 {
				counts[places[j].of][k&(1<<10-1)]++
				break
			}
		}
	}
	narrow(10)
	for i, p := range places {
		if p.bits == 0 {
			out[i] = float32(math.NaN())
			continue
		}
		b := p.bits
		if b>>31 != 0 {
			b ^= 1 << 31
		} else {
			b = ^b
		}
		out[i] = math.Float32frombits(b)
	}
}
