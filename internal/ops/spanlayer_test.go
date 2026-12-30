package ops

import (
	"bytes"
	"image"
	"image/draw"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestSpanLayer: an overlay kept as the runs of its rows that are not
// transparent draws as the whole one, RGBA and NRGBA, faded or not, wherever
// its copies lie, and gives its memory back.
func TestSpanLayer(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 1))
	for round := range 60 {
		b := image.Rect(0, 0, r.IntN(90)+1, r.IntN(60)+1).Add(image.Pt(r.IntN(9)-4, r.IntN(9)-4))
		n := image.NewNRGBA(b)
		for y := range b.Dy() {
			x0, x1 := r.IntN(b.Dx()+1), r.IntN(b.Dx()+1)
			for x := range b.Dx() {
				p := n.Pix[y*n.Stride+4*x:][:4]
				for i := range p {
					p[i] = uint8(r.Uint32())
				}
				if x < x0 || x > x1 || r.IntN(4) == 0 {
					p[3] = 0 // the colours under it stay
				}
			}
		}
		var top image.Image = n
		if round%2 == 0 {
			m := image.NewRGBA(b)
			draw.Draw(m, b, n, b.Min, draw.Src)
			top = m
		}
		opacity := []float64{0, 0.4}[round/2%2]
		base := image.NewRGBA(image.Rect(0, 0, 130, 100))
		for i := range base.Pix {
			base.Pix[i] = uint8(r.Uint32())
			if i%4 == 3 {
				base.Pix[i] = 255
			}
		}
		env := pipeline.NewEnv(0, "")
		l, err := CollectLayer(pipeline.FromImage(top, env), nil, opacity, BlendOver)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := l.(*spanLayer); !ok {
			t.Fatalf("held as %T", l)
		}
		x, y, gx, gy := r.IntN(80)-40, r.IntN(80)-40, r.IntN(20)-min(4, b.Dx()-1), r.IntN(20)
		s, err := OverlayLayerTiled(pipeline.FromImage(base, env), l, x, y, gx, gy, BlendOver)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pipeline.Collect(s)
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if n := env.Budget.Used(); n != 0 {
			t.Errorf("round %d: %d bytes not given back", round, n)
		}
		var whole image.Image = top
		if opacity != 0 {
			whole = Fade(top, opacity)
		}
		want := image.NewRGBA(base.Rect)
		copy(want.Pix, base.Pix)
		for j := -120; j < 120; j++ {
			for i := -120; i < 120; i++ {
				at := b.Sub(b.Min).Add(image.Pt(x+i*(b.Dx()+gx), y+j*(b.Dy()+gy)))
				if at.Overlaps(base.Rect) {
					draw.Draw(want, at, whole, b.Min, draw.Over)
				}
			}
		}
		if !bytes.Equal(got.(*image.RGBA).Pix, want.Pix) {
			t.Fatalf("round %d (%v, opacity %v): other pixels", round, b, opacity)
		}
	}
}

// TestSum16: the sums of a scaled turn, with vector instructions and
// without, to the bit.
func TestSum16(t *testing.T) {
	if !useWindowSIMD {
		t.Skip("no vector instructions")
	}
	r := rand.New(rand.NewPCG(5, 5))
	pix := make([]uint8, 4*40*12)
	for i := range pix {
		pix[i] = uint8(r.Uint32())
	}
	for range 20000 {
		var xo, yo [4]int
		var wx, wy, a, b [4]float64
		for i := range 4 {
			xo[i], yo[i] = 4*r.IntN(40), 160*r.IntN(12)
		}
		catmullRom(&wx, r.Float64())
		catmullRom(&wy, r.Float64())
		sum16(&a, pix, &xo, &yo, &wx, &wy)
		sum16SIMD(&b, &pix[0], &xo, &yo, &wx, &wy)
		if a != b {
			t.Fatalf("%v, want %v", b, a)
		}
	}
}
