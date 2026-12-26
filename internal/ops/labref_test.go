package ops

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// colours is a picture of random colours, some of them again and again,
// white and black among them, and of every kind of alpha if not opaque.
func colours(rng *rand.Rand, w, h int, opaque bool) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		v := rng.Uint32()
		p := m.Pix[i : i+4]
		copy(p, []uint8{uint8(v), uint8(v >> 8), uint8(v >> 16), 255})
		switch v >> 5 & 7 {
		case 0:
			copy(p, []uint8{255, 255, 255})
		case 1:
			copy(p, []uint8{0, 0, 0})
		case 2:
			copy(p, []uint8{p[0] | 250, p[1] | 250, p[2] | 250})
		case 3:
			if i > 0 {
				copy(p, m.Pix[i-4:i-1])
			}
		}
		if !opaque {
			p[3] = uint8(max(0, min(255, int(v>>24)*2-128)))
		}
	}
	return m
}

// TestLabSame: the operations in L*a*b*, the greys of linear light and the
// channels recombined give the same pixels with SIMD as without.
func TestLabSame(t *testing.T) {
	if !useLabSIMD {
		t.Skip("no SIMD")
	}
	defer func() { useLabSIMD = true }()
	rng := rand.New(rand.NewPCG(113, 114))
	mix := [4][4]float64{{0.3, -0.7, 1.4, 0.1}, {1e200, -1e200, 1, 0}, {0.2, 0.3, 0.5, -0.2}, {0.5, 0.1, 0, 0.8}}
	ops := map[string]func(pipeline.Source) (pipeline.Source, error){
		"modulate":  func(s pipeline.Source) (pipeline.Source, error) { return Modulate(s, 1.1, 1.4, 33, 2) },
		"huge":      func(s pipeline.Source) (pipeline.Source, error) { return Modulate(s, 1e300, 1e300, 33, 1e30) },
		"normalize": func(s pipeline.Source) (pipeline.Source, error) { return Normalize(s, 10, 80) },
		"sharpen":   func(s pipeline.Source) (pipeline.Source, error) { return SharpenLab(s, 1.6, 1, 2, 2, 10, 20) },
		"sharpen a lot": func(s pipeline.Source) (pipeline.Source, error) {
			return SharpenLab(s, 40, 900, 900, 2, 1000, 2000)
		},
		"grey":      func(s pipeline.Source) (pipeline.Source, error) { return GrayscaleLinear(s), nil },
		"threshold": func(s pipeline.Source) (pipeline.Source, error) { return Threshold(s, 130), nil },
		"tint":      func(s pipeline.Source) (pipeline.Source, error) { return Tint(s, color.RGBA{200, 90, 20, 255}), nil },
		"recomb":    func(s pipeline.Source) (pipeline.Source, error) { return Recomb(s, mix, false), nil },
		"recomb alpha": func(s pipeline.Source) (pipeline.Source, error) {
			return Recomb(s, mix, true), nil
		},
	}
	for name, op := range ops {
		for w := 1; w < 70; w += 1 + rng.IntN(5) {
			for _, opaque := range []bool{true, false} {
				m := colours(rng, w, 19, opaque)
				var got [2]image.Image
				for i := range got {
					useLabSIMD = i == 0
					s, err := op(testutil.Chopped(m, 7))
					if err == nil {
						got[i], err = pipeline.Collect(s)
					}
					if err != nil {
						t.Fatal(name, err)
					}
				}
				if a, b := pixelsOf(got[0]), pixelsOf(got[1]); !bytes.Equal(a, b) {
					t.Errorf("%s, %d wide, opaque %v: other pixels", name, w, opaque)
				}
			}
		}
	}
	// White is past the end of the table of cube roots: what is read off it
	// there is the cube root all the same.
	tb := labTables()
	for v := float32(1); v < 1+4.0/(1<<23); v = math.Nextafter32(v, 2) {
		x := float32(v * cbrtSteps)
		if got := tb.cbrt[cbrtSteps] + float32((tb.cbrt[cbrtSteps+1]-tb.cbrt[cbrtSteps])*(x-cbrtSteps)); got != tb.f(v) {
			t.Errorf("f(%v) is %v, %v off the table", v, tb.f(v), got)
		}
	}
}

func pixelsOf(m image.Image) []uint8 {
	switch m := m.(type) {
	case *image.NRGBA:
		return m.Pix
	case *image.Gray:
		return m.Pix
	}
	return nil
}
