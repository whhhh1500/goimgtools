package ops

import (
	"encoding/binary"
	"image"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// spanLayer is an overlay held to be repeated, of each row only the run from
// its first pixel that is not transparent to its last: of a turned line of
// text, a fifth or so of the picture. Only for BlendOver, where a transparent
// pixel leaves the image as it is.
type spanLayer struct {
	env      *pipeline.Env
	b        image.Rectangle
	rows     []image.Image // row by row; nil for one transparent all over
	rgba     []image.RGBA  // what rows points at, or nrgba
	nrgba    []image.NRGBA
	reserved int64
}

func newSpanLayer(env *pipeline.Env, b image.Rectangle) (*spanLayer, error) {
	l := &spanLayer{env: env, b: b}
	if err := l.reserve(int64(b.Dy()) * 80); err != nil {
		return nil, err
	}
	l.rows = make([]image.Image, b.Dy())
	return l, nil
}

func (l *spanLayer) reserve(n int64) error {
	if err := l.env.Budget.Reserve(n, "overlay image"); err != nil {
		return err
	}
	l.reserved += n
	return nil
}

// add keeps the rows r of the layer, held in m, an *image.RGBA or an
// *image.NRGBA as all of the layer's; false for another type.
func (l *spanLayer) add(m image.Image, r image.Rectangle) (bool, error) {
	var row func(y int) []uint8
	seen := uint32(0xffffffff) // the bits of a pixel that is not transparent
	n, _ := m.(*image.NRGBA)
	if n != nil {
		row = func(y int) []uint8 { return n.Pix[n.PixOffset(r.Min.X, y):][:4*r.Dx()] }
		seen = 0xff000000
		if l.nrgba == nil {
			l.nrgba = make([]image.NRGBA, l.b.Dy())
		}
	} else if p, ok := m.(*image.RGBA); ok {
		row = func(y int) []uint8 { return p.Pix[p.PixOffset(r.Min.X, y):][:4*r.Dx()] }
		if l.rgba == nil {
			l.rgba = make([]image.RGBA, l.b.Dy())
		}
	} else {
		return false, nil
	}
	total := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		x0, x1 := span(row(y), seen)
		total += 4 * (x1 - x0)
	}
	if err := l.reserve(int64(total)); err != nil {
		return true, err
	}
	pix := make([]uint8, total)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		p := row(y)
		x0, x1 := span(p, seen)
		if x0 == x1 {
			continue
		}
		w := copy(pix, p[4*x0:4*x1])
		at := image.Rect(r.Min.X+x0, y, r.Min.X+x1, y+1)
		if i := y - l.b.Min.Y; n != nil {
			l.nrgba[i] = image.NRGBA{Pix: pix[:w:w], Stride: w, Rect: at}
			l.rows[i] = &l.nrgba[i]
		} else {
			l.rgba[i] = image.RGBA{Pix: pix[:w:w], Stride: w, Rect: at}
			l.rows[i] = &l.rgba[i]
		}
		pix = pix[w:]
	}
	return true, nil
}

// span is the pixels of row from the first with one of the bits seen to the
// last.
func span(row []uint8, seen uint32) (x0, x1 int) {
	x1 = len(row) / 4
	for x0 < x1 && binary.LittleEndian.Uint32(row[4*x0:])&seen == 0 {
		x0++
	}
	for x1 > x0 && binary.LittleEndian.Uint32(row[4*x1-4:])&seen == 0 {
		x1--
	}
	return x0, x1
}

func (l *spanLayer) Bounds() image.Rectangle { return l.b }

func (l *spanLayer) Rows(y0, y1 int, f func(image.Image, image.Rectangle) error) error {
	for y := y0; y < y1; y++ {
		if m := l.rows[y-l.b.Min.Y]; m != nil {
			if err := f(m, m.Bounds()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (l *spanLayer) Finish() error { return nil }

func (l *spanLayer) Close() error {
	l.env.Budget.Release(l.reserved)
	l.reserved, l.rows, l.rgba, l.nrgba = 0, nil, nil, nil
	return nil
}
