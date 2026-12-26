package quant

import (
	"bytes"
	"fmt"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestSIMDSame: the palette and every index are the same with the SIMD
// passes and without, on photographs, noise, gradients and soft edges,
// for palettes large and small, also with next to no room for the search's
// cells.
func TestSIMDSame(t *testing.T) {
	if !useSIMD {
		t.Skip("no SIMD passes")
	}
	defer func() { useSIMD = true }()
	r := rand.New(rand.NewPCG(1, 2))
	for i, w := range []int{1, 9, 62, 131} {
		h := 40 + 13*i
		for _, kind := range []string{"photo", "noise", "gradient", "soft", "holes"} {
			m := testutil.Natural(301, h, uint64(i)+1).SubImage(image.Rect(0, 0, w, h)).(*image.NRGBA)
			for y := range h {
				for x := range w {
					p := m.Pix[m.PixOffset(x, y):][:4]
					switch kind {
					case "noise":
						p[0], p[1], p[2] = uint8(r.Uint32()), uint8(r.Uint32()), uint8(r.Uint32())
					case "gradient":
						p[0], p[1], p[2] = uint8(x*255/w), uint8(y*255/h), uint8((x+y)/3)
					case "soft":
						p[3] = uint8(max(0, min(255, 4*x-2*y+90)))
					case "holes":
						if r.IntN(5) == 0 {
							p[3] = uint8(r.Uint32())
						}
					}
				}
			}
			for _, colors := range []int{2, 37, 256} {
				for _, o := range []Options{{Colors: colors}, {Colors: colors, NoDither: true}, {Colors: colors, FrameRows: 11}} {
					for _, limit := range []int64{1 << 40, 3 << 20} {
						var out [2]*image.Paletted
						for k := range out {
							useSIMD = k == 1
							env := &pipeline.Env{Budget: pipeline.NewBudget(limit), TempDir: t.TempDir()}
							src, err := Quantize(testutil.ChoppedEnv(m, 7, env), &o)
							if err != nil {
								t.Fatal(err)
							}
							out[k] = collect(t, src, colors)
							src.Close()
						}
						name := fmt.Sprintf("%s %dx%d, %+v, limit %d", kind, w, h, o, limit)
						if !samePalette(out[0].Palette, out[1].Palette) {
							t.Fatalf("%s: another palette", name)
						}
						if !bytes.Equal(out[0].Pix, out[1].Pix) {
							t.Fatalf("%s: other indexes", name)
						}
					}
				}
			}
		}
	}
}

// TestRowPassesSame: activity and weights are what they are a pixel at a
// time, on rows of every length up to 40.
func TestRowPassesSame(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for w := 1; w <= 40; w++ {
		rows := [3][]byte{make([]byte, 4*w), make([]byte, 4*w), make([]byte, 4*w)}
		for _, row := range rows {
			for i := range row {
				if row[i] = uint8(r.Uint32()); w%2 == 0 {
					row[i] = 100 + row[i]%4
				}
			}
		}
		act := make([]uint16, w)
		activity(act, rows[0], rows[1], rows[2])
		wt := make([]uint8, w)
		weights(wt, rows[1], 0)
		if w > 9 {
			weights(wt[9:], rows[1], 9)
		}
		at := func(row []byte, x, c int) int { return int(row[4*max(0, min(x, w-1))+c]) }
		for x := range w {
			var along, across int
			for c := range 4 {
				v := 2 * at(rows[1], x, c)
				h := v - at(rows[1], x-1, c) - at(rows[1], x+1, c)
				v -= at(rows[0], x, c) + at(rows[2], x, c)
				along += max(h, -h)
				across += max(v, -v)
			}
			if int(act[x]) != along+across {
				t.Fatalf("width %d: activity %d at %d, want %d", w, act[x], x, along+across)
			}
			if want := max(1, 4-along/2); int(wt[x]) != want {
				t.Fatalf("width %d: weight %d at %d, want %d", w, wt[x], x, want)
			}
		}
	}
}

// TestShares: the share of an error from the table is the quotient.
func TestShares(t *testing.T) {
	s := shares()
	for a := calmActivity + 1; a < len(s); a += 1 + a/40 {
		for ds := 0; ds < 1<<15; ds++ {
			if got, want := uint64(ds)*uint64(s[a])>>32, uint64(ds*errorPerAct/((a-calmActivity)*colorScale)); got != want {
				t.Fatalf("activity %d, error %d: %d, want %d", a, ds, got, want)
			}
		}
	}
}

// TestCellSame: the entries kept for a cell are the same with cellSIMD and
// without, for palettes of any size, opaque or not, and cells anywhere.
func TestCellSame(t *testing.T) {
	if !useSIMD {
		t.Skip("no SIMD passes")
	}
	r := rand.New(rand.NewPCG(5, 6))
	for i := range 4000 {
		pal := make([][4]int32, 1+r.IntN(256))
		narrow := 1 + r.IntN(255) // close together too
		for j := range pal {
			a := uint8(255)
			if i%3 == 0 {
				a = uint8(r.IntN(256))
			}
			pal[j] = coords(uint8(r.IntN(narrow)), uint8(r.IntN(narrow)), uint8(r.IntN(narrow)), a)
		}
		s := newSearcher(pal, nil)
		var lo, hi [4]int32
		for c, most := range [4]int32{maxC, maxC, maxC, maxA} {
			lo[c] = r.Int32N(most + 1)
			hi[c] = min(lo[c]+[3]int32{0, 63, 127}[r.IntN(3)], most)
			if r.IntN(20) == 0 {
				hi[c] = most
			}
		}
		got := s.within(&lo, &hi)
		s.short = nil
		if want := s.within(&lo, &hi); got != want {
			t.Fatalf("palette of %d, cell %v to %v: %x, want %x", len(pal), lo, hi, got, want)
		}
	}
}
