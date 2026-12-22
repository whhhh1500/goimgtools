package jpegstream

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestTrellisSame: the AC trellis chooses what the plain search over every
// earlier coefficient does (trellisBlockRef, mozjpeg's), the farthest and
// shortest of equals included.
func TestTrellisSame(t *testing.T) {
	rng := rand.New(rand.NewPCG(71, 72))
	for _, step := range []int{1, 2, 7, 16, 60, 255} {
		for q := range quantIndex(2) {
			e := &encoder{}
			for i := range e.quant[q] {
				e.quant[q][i] = byte(min(255, max(1, step*(8+i)/16+rng.IntN(3))))
			}
			tt := e.trellisTables(q)
			for round := range 3000 {
				var b block
				spread := float64(int(4) << (round % 11))
				for i := range b {
					if rng.IntN(1+round%7) == 0 {
						b[i] = int32(max(-16000, min(16000, rng.NormFloat64()*spread/float64(1+i%8+i/8))))
					}
				}
				if round%50 == 0 {
					for i := range b { // ties: whole steps
						b[i] = 8 * int32(tt.q[zigOf(i)]) * int32(rng.IntN(3)-1)
					}
				}
				var got, want qblock
				in := b
				g, w := tt.trellisBlock(&b, &got), tt.trellisBlockRef(&in, &want)
				if got != want || g != w {
					t.Fatalf("step %d, table %d, round %d: %v, want %v", step, q, round, got, want)
				}
			}
		}
	}
}

func zigOf(nat int) int {
	for z, n := range unzig {
		if int(n) == nat {
			return z
		}
	}
	panic("no such place")
}

// trellisBlockRef is trellisBlock as it was first written.
func (t *trellisTables) trellisBlockRef(b *block, zz *qblock) dcChoice {
	// lambda for this block, from the energy of its AC coefficients.
	var norm float64
	for i := 1; i < blockSize; i++ {
		v := float64(b[i])
		norm += float64(v * v)
	}
	norm /= 63
	lambda := t.lambda1 / (t.lambda2 + norm)

	var (
		zeroDist [blockSize]float64 // distortion of zeroing 1..i
		cost     [blockSize]float64 // best cost of coding 1..i, i coded
		runStart [blockSize]int
		val      [blockSize]int32 // the value chosen at i, signed
	)
	for i := 1; i < blockSize; i++ {
		z := unzig[i]
		x := b[z]
		sign := int32(1)
		if x < 0 {
			x, sign = -x, -1
		}
		q := 8 * int32(t.q[i])
		w := float64(lambda * t.weight[i])
		zeroDist[i] = zeroDist[i-1] + float64(float64(x)*float64(x)*w)
		qval := (x + q/2) / q
		if qval == 0 {
			val[i], cost[i] = 0, math.MaxFloat64
			continue
		}
		qval = min(qval, 1<<10-1) // 8-bit samples: AC magnitudes of 10 bits
		// Candidates: the largest value of each bit length up to qval's,
		// and qval itself.
		n := bitLen(qval)
		cost[i] = math.MaxFloat64
		for j := 0; j < i; j++ {
			if j != 0 && val[j] == 0 {
				continue
			}
			run := i - 1 - j
			zrl := run >> 4
			if zrl > 0 && t.acLen[0xf0] == 0 {
				continue
			}
			runBits := zrl * t.acLen[0xf0]
			run &= 15
			for k := 0; k < n; k++ {
				cand := qval
				if k < n-1 {
					cand = 2<<k - 1
				}
				code := t.acLen[run<<4|(k+1)]
				if code == 0 {
					continue
				}
				d := float64(cand*q - x)
				c := float64(code+k+1+runBits) + float64(d*d*w)
				c += zeroDist[i-1] - zeroDist[j] + cost[j]
				if c < cost[i] {
					cost[i], val[i], runStart[i] = c, cand*sign, j
				}
			}
		}
	}
	// The end of the block: after the last coefficient worth coding, an
	// end-of-block code unless it is the last position.
	eob := float64(t.acLen[0])
	last := 0
	best := zeroDist[blockSize-1] + eob
	for i := 1; i < blockSize; i++ {
		if val[i] == 0 {
			continue
		}
		c := cost[i] + zeroDist[blockSize-1] - zeroDist[i]
		if i < blockSize-1 {
			c += eob
		}
		if c < best {
			best, last = c, i
		}
	}
	// Walk back the chosen path; everything off it is zero.
	for i := 1; i < blockSize; i++ {
		zz[i] = 0
	}
	for i := last; i > 0; i = runStart[i] {
		zz[i] = int16(val[i])
	}

	dq := 8 * int32(t.q[0])
	x := b[0]
	if x >= 0 {
		zz[0] = int16((x + dq/2) / dq)
	} else {
		zz[0] = -int16((-x + dq/2) / dq)
	}
	return dcChoice{x: x, weight: float64(lambda * t.weight[0])}
}
