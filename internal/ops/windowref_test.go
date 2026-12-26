package ops

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

func noiseRows(rng *rand.Rand, rows, w int) [][]uint8 {
	win := make([][]uint8, rows)
	for i := range win {
		win[i] = make([]uint8, 4*w)
		for k := range win[i] {
			win[i][k] = uint8(rng.Uint32()) | uint8(rng.IntN(5)/4*255)
		}
	}
	return win
}

// TestConvolvePacked: three channels summed in a word give what each summed
// alone gives, up to the largest weights taken so, in rows narrower than
// the window too.
func TestConvolvePacked(t *testing.T) {
	rng := rand.New(rand.NewPCG(101, 102))
	for _, c := range []struct{ w, width, height, most int }{{200, 3, 3, 9}, {37, 5, 3, 60}, {2, 7, 7, 80}, {1, 3, 1, 1300}, {64, 1, 1, 4112}, {50, 1, 5, 800}, {90, 9, 9, 50}, {4, 3, 3, 9}, {5, 5, 1, 40}, {9, 9, 9, 50}, {71, 3, 5, 200}} {
		for round := range 40 {
			k, fk := make([]int64, c.width*c.height), make([]float64, c.width*c.height)
			for i := range k {
				k[i] = int64(rng.IntN(2*c.most+1) - c.most)
				if round == 0 {
					k[i] = int64(c.most) // the largest sums
				} else if round == 1 {
					k[i] = -int64(c.most)
				}
			}
			scale, offset := 1.0, 0.0
			if round%3 == 2 {
				scale, offset = float64(rng.IntN(400)-200)+0.5, float64(rng.IntN(300))-20.25
			}
			win := noiseRows(rng, c.height, c.w)
			got, want := make([]uint8, 4*c.w), make([]uint8, 4*c.w)
			rx, ry := c.width/2, c.height/2
			convolvePacked(win, got, c.w, rx, ry, c.width, k, scale, offset, make([]int64, c.w), make([]int64, c.w+2*rx))
			convolveRow(win, want, c.w, rx, ry, c.width, make([]int, c.width), true, k, fk, scale, offset)
			if !bytes.Equal(got, want) {
				t.Fatalf("%+v, round %d: other pixels", c, round)
			}
			if useWindowSIMD && c.w >= tapsAlong {
				clear(got)
				if tapsMaker(c.w, rx, ry, c.width, k, scale, offset)()(win, got); !bytes.Equal(got, want) {
					t.Fatalf("%+v, round %d: other pixels with SIMD", c, round)
				}
			}
		}
	}
}

// TestMedianRow: the window's histograms moved along give the value of
// each rank that sorting the window gives.
func TestMedianRow(t *testing.T) {
	rng := rand.New(rand.NewPCG(103, 104))
	for _, c := range []struct{ w, r, rank, channels int }{{90, 2, 12, 3}, {60, 3, 0, 4}, {60, 3, 48, 4}, {5, 4, 40, 3}, {1, 2, 7, 4}, {130, 10, 220, 3}} {
		win := noiseRows(rng, 2*c.r+1, c.w)
		got := make([]uint8, 4*c.w)
		medianRow(win, got, c.w, c.r, c.rank, c.channels)
		for x := range c.w {
			for ch := range 4 {
				want := win[c.r][4*x+ch]
				if ch < c.channels {
					var v []uint8
					for _, row := range win {
						for i := x - c.r; i <= x+c.r; i++ {
							v = append(v, row[4*max(0, min(i, c.w-1))+ch])
						}
					}
					slices.Sort(v)
					want = v[c.rank]
				}
				if got[4*x+ch] != want {
					t.Fatalf("%+v: pixel %d, channel %d: %d, want %d", c, x, ch, got[4*x+ch], want)
				}
			}
		}
	}
}

// TestRankRow: with SIMD the values of each rank are those of medianRow, in
// rows of every width from the narrowest it takes, of noise and of nearly
// even tones.
func TestRankRow(t *testing.T) {
	if !useWindowSIMD {
		t.Skip("no SIMD")
	}
	rng := rand.New(rand.NewPCG(107, 108))
	for r := range rankMost/2 + 1 {
		size := 2*r + 1
		for w := 1; w < 70; w++ {
			win := noiseRows(rng, size, w)
			if w%2 == 0 {
				for _, row := range win {
					for i := range row {
						row[i] = 120 + row[i]%9
					}
				}
			}
			for _, rank := range []int{0, size * size / 2, size*size - 1, rng.IntN(size * size)} {
				got, want := make([]uint8, 4*w), make([]uint8, 4*w)
				rankMaker(w, r, rank, 4)()(win, got)
				medianRow(win, want, w, r, rank, 4)
				if !bytes.Equal(got, want) {
					t.Fatalf("window %d, rank %d, %d wide: other values", size, rank, w)
				}
			}
		}
	}
}
