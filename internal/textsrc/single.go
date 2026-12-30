package textsrc

import (
	"image"
	"image/draw"
	"io"
)

// A single line of text, as a watermark mostly is, is not drawn in a window
// that holds it whole: its glyphs, or with an outline or a shadow the planes
// of those, are kept as coverage, a byte a pixel, and the rows are painted
// from them a few at a time. The pixels are the same: each is painted with
// the same colours and coverage in the same order.

// chunkBytes is about how much of a single line is painted at a time.
const chunkBytes = 64 << 10

// single is what a line drawn that way is painted from.
type single struct {
	marks []mark
	// chunk holds the rows painted last, y the next to paint.
	chunk *image.RGBA
	y     int
	// room is how many bytes of glyphs the budget has been asked for, used
	// how many there are; err is what it said to more.
	room, used int64
	err        error
	recording  bool // the glyphs drawn go to marks
}

// mark is coverage painted in one colour, in the coordinates of the image.
type mark struct {
	m   *image.Alpha
	ink *image.Uniform
}

// chunkRows is how many rows of a single line are painted at a time.
func (s *source) chunkRows() int { return min(max(1, chunkBytes/(4*max(s.w, 1))), s.h) }

// glyph draws a glyph's coverage m, the part dr of it from sp on, on dst in
// src, or keeps it for a single line.
func (s *source) glyph(dst draw.Image, dr image.Rectangle, src image.Image, m image.Image, sp image.Point) {
	if s.one == nil || !s.one.recording {
		draw.DrawMask(dst, dr, src, image.Point{}, m, sp, draw.Over)
		return
	}
	r := dr.Intersect(s.Bounds())
	if r.Empty() || s.one.err != nil {
		return
	}
	n := int64(r.Dx()) * int64(r.Dy())
	if more := s.one.used + n - s.one.room; more > 0 {
		if s.one.err = s.env.Budget.Reserve(more, "text glyphs"); s.one.err != nil {
			return
		}
		s.reserved += more
		s.one.room += more
	}
	s.one.used += n
	a := image.NewAlpha(r)
	draw.Draw(a, r, m, sp.Add(r.Min.Sub(dr.Min)), draw.Src)
	ink, ok := src.(*image.Uniform)
	if !ok {
		ink = s.fg // not reached: glyphs are drawn in one colour
	}
	s.one.marks = append(s.one.marks, mark{a, ink})
}

// planes draws the line of a single one with an outline or a shadow (glyphs
// draws its shape) into planes of coverage: the shadow, cast by the outlined
// text and softened, the outline, and the text, painted in that order.
func (s *source) planes(glyphs func(dst draw.Image, src image.Image)) {
	area := image.Rect(0, s.pad-s.m, s.w, s.pad+s.lineH+s.m)
	shape, other := s.maskA, s.maskB
	shape.Rect, other.Rect = area, area
	glyphs(shape, image.Opaque)
	outlined := shape
	if s.strokeC != nil {
		dilate(other, shape, s.stroke, s.tmp)
		outlined = other
	}
	if s.shadowC != nil {
		shadow := *outlined
		if s.shadowR > 0 {
			if s.strokeC == nil {
				shadow = *other
			} else {
				shadow.Pix = make([]uint8, len(outlined.Pix))
			}
			copy(shadow.Pix, outlined.Pix)
			blur(&shadow, s.shadowR, s.tmp)
		}
		shadow.Rect = area.Add(s.shadowOff)
		s.one.marks = append(s.one.marks, mark{&shadow, s.shadowC})
	}
	if s.strokeC != nil {
		s.one.marks = append(s.one.marks, mark{other, s.strokeC})
	}
	s.one.marks = append(s.one.marks, mark{shape, s.fg})
}

// nextOfOne is Next for a single line.
func (s *source) nextOfOne() (image.Image, error) {
	o := s.one
	if o.y >= s.h {
		return nil, io.EOF
	}
	if o.y == 0 {
		s.drawLine(0)
		if o.err != nil {
			return nil, o.err
		}
	}
	r := image.Rect(0, o.y, s.w, min(o.y+o.chunk.Rect.Dy(), s.h))
	o.y = r.Max.Y
	out := &image.RGBA{Pix: o.chunk.Pix[:r.Dy()*o.chunk.Stride], Stride: o.chunk.Stride, Rect: r}
	draw.Draw(out, r, s.bg, image.Point{}, draw.Src)
	for _, k := range o.marks {
		if in := r.Intersect(k.m.Rect); !in.Empty() {
			draw.DrawMask(out, in, k.ink, image.Point{}, k.m, in.Min, draw.Over)
		}
	}
	return out, nil
}
