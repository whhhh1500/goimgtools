package pipeline_test

import (
	"image"
	"image/color"
	"io"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// changing gives strips of RGBA, YCbCr and grey by turns, of 1 to 16 rows.
type changing struct {
	y, n int
	env  *pipeline.Env
}

const changingW, changingH = 37, 400

func (c *changing) Env() *pipeline.Env      { return c.env }
func (c *changing) Bounds() image.Rectangle { return image.Rect(0, 0, changingW, changingH) }
func (c *changing) ColorModel() color.Model { return color.RGBAModel }
func (c *changing) Close() error            { return nil }
func (c *changing) Next() (image.Image, error) {
	if c.y >= changingH {
		return nil, io.EOF
	}
	c.n++
	r := image.Rect(0, c.y, changingW, min(changingH, c.y+c.n*7%16+1))
	if c.y%2 == 1 {
		r.Max.Y = c.y + 1
	}
	c.y = r.Max.Y
	fill := func(p []uint8, k int) {
		for i := range p {
			p[i] = uint8(i*k + c.n*31)
		}
	}
	switch c.n % 5 {
	case 0, 1:
		m := image.NewRGBA(r)
		fill(m.Pix, 7)
		return m, nil
	case 2:
		m := image.NewGray(r)
		fill(m.Pix, 5)
		return m, nil
	}
	m := image.NewYCbCr(r, []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422,
		image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410}[c.n%6])
	fill(m.Y, 3)
	fill(m.Cb, 11)
	fill(m.Cr, 13)
	return m, nil
}

// TestAsyncTypes: strips that change their type come through Async as they
// were, in buffers used again for another type.
func TestAsyncTypes(t *testing.T) {
	env := pipeline.NewEnv(0, "")
	a, want := pipeline.Async(&changing{env: env}), &changing{env: env}
	for {
		w, werr := want.Next()
		g, err := a.Next()
		if err != werr {
			t.Fatalf("%v, want %v", err, werr)
		}
		if err == io.EOF {
			break
		}
		if g.Bounds() != w.Bounds() || g.ColorModel() != w.ColorModel() {
			t.Fatalf("strip %v, want %v", g.Bounds(), w.Bounds())
		}
		b := w.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if g.At(x, y) != w.At(x, y) {
					t.Fatalf("%T %v: pixel %d,%d is %v, want %v", w, b, x, y, g.At(x, y), w.At(x, y))
				}
			}
		}
	}
	a.Close()
	if n := env.Budget.Used(); n != 0 {
		t.Errorf("%d bytes not given back", n)
	}
}
