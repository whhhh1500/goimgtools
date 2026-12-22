package ops

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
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
	for _, c := range []struct{ w, width, height, most int }{{200, 3, 3, 9}, {37, 5, 3, 60}, {2, 7, 7, 80}, {1, 3, 1, 1300}, {64, 1, 1, 4112}, {50, 1, 5, 800}, {90, 9, 9, 50}} {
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

// TestBicubicWindows: the windows read from one tile, or put together from
// two or four, give what the pixels read one by one give.
func TestBicubicWindows(t *testing.T) {
	rng := rand.New(rand.NewPCG(105, 106))
	r := &rotated{sw: 3*tileSide - 5, sh: 2*tileSide + 7, tilesX: 3, tilesY: 3, pil: &pillowMap{bands: 4}}
	sc, err := pipeline.NewScratch(pipeline.NewEnv(0, t.TempDir()), 9*tileBytes)
	if err != nil {
		t.Fatal(err)
	}
	defer sc.Close()
	b := make([]uint8, 9*tileBytes)
	for i := range b {
		b[i] = uint8(rng.Uint32())
	}
	if _, err := sc.WriteAt(b, 0); err != nil {
		t.Fatal(err)
	}
	r.sc = sc
	c := newTileCache(9, 2) // so few that the tiles of a window displace one another
	at := func(x, y int) ([4]uint8, error) {
		x, y = max(0, min(x, r.sw-1)), max(0, min(y, r.sh-1))
		return [4]uint8(b[((y/tileSide)*3+x/tileSide)*tileBytes+((y%tileSide)*tileSide+x%tileSide)*4:]), nil
	}
	for n := range 60000 {
		x, y := rng.Float64()*float64(r.sw), rng.Float64()*float64(r.sh)
		if n%4 == 0 {
			x, y = math.Floor(x)+0.5, math.Floor(y*2)/2
		}
		r.pil.bands = 3 + n%2
		got, ok, err := r.pillowBicubic(x, y, at, c)
		if err != nil {
			t.Fatal(err)
		}
		want, wok, _ := r.pillowBicubic(x, y, at, nil)
		if got != want || ok != wok {
			t.Fatalf("(%v, %v): %v %v, want %v %v", x, y, got, ok, want, wok)
		}
	}
}
