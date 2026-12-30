package ops

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"io"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// Layer is an overlay as Overlay draws it: its bounds, and its pixels a run
// of rows at a time, so that a layer need not be held whole.
type Layer interface {
	Bounds() image.Rectangle
	// Rows calls f with runs r of the rows y0 to y1 of the layer, one after
	// the other, at its full width or what of it is not transparent (see
	// spanLayer), and images that hold them ready to draw (faded, and of the
	// type the blend mode takes; they may hold more than r). They are valid
	// during the call only. A streamed layer is asked for its rows from the
	// top down.
	Rows(y0, y1 int, f func(m image.Image, r image.Rectangle) error) error
	// Finish reads what is left of the layer once the image is done, so
	// that a broken overlay is reported also where none of it shows.
	Finish() error
	Close() error
}

// look prepares rows of an overlay for drawing: faded, and as NRGBA for a
// blend mode other than BlendOver (drawBlend takes NRGBA).
type look struct {
	fade  bool
	k     uint32      // the opacity in 255ths
	mul   *[256]uint8 // v·k/255 rounded, as Fade works it out, for every v
	nrgba bool
	tmp   rgbaBand
	ntmp  rgbaBand
}

func newLook(env *pipeline.Env, opacity float64, mode int) look {
	return look{
		fade:  opacity != 0 && opacity != 1,
		k:     uint32(float64(opacity*255) + 0.5),
		nrgba: mode != BlendOver,
		tmp:   rgbaBand{env: env},
		ntmp:  rgbaBand{env: env},
	}
}

// scale multiplies every byte of the rows r of m by the opacity (as Fade),
// from a table: a division a byte took longer than the drawing.
func (l *look) scale(m *image.RGBA, r image.Rectangle) {
	if l.mul == nil {
		l.mul = new([256]uint8)
		for v := range l.mul {
			l.mul[v] = uint8((uint32(v)*l.k + 127) / 255)
		}
	}
	mul := l.mul
	for y := r.Min.Y; y < r.Max.Y; y++ {
		p := m.Pix[m.PixOffset(r.Min.X, y):][:4*r.Dx()]
		for i, v := range p {
			p[i] = mul[v]
		}
	}
}

// of returns the rows r of m ready to draw. own tells that m is an RGBA
// the caller does not need again, to be faded where it is.
func (l *look) of(m image.Image, r image.Rectangle, own bool) (image.Image, error) {
	if l.fade {
		t, ok := m.(*image.RGBA)
		if !own || !ok {
			var err error
			if t, err = l.tmp.get(r); err != nil {
				return nil, err
			}
			draw.Draw(t, r, m, r.Min, draw.Src)
		}
		l.scale(t, r)
		m = t
	}
	if l.nrgba {
		if _, ok := m.(*image.NRGBA); !ok {
			n, err := l.ntmp.getNRGBA(r)
			if err != nil {
				return nil, err
			}
			draw.Draw(n, r, m, r.Min, draw.Src)
			m = n
		}
	}
	return m, nil
}

func (l *look) release() { l.tmp.release(); l.ntmp.release() }

// toNRGBA turns the RGBA m into NRGBA where it is, a row at a time, as
// drawing it on an NRGBA would.
func toNRGBA(env *pipeline.Env, m *image.RGBA) (*image.NRGBA, error) {
	b := m.Rect
	row := rgbaBand{env: env}
	defer row.release()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		r := image.Rect(b.Min.X, y, b.Max.X, y+1)
		n, err := row.getNRGBA(r)
		if err != nil {
			return nil, err
		}
		draw.Draw(n, r, m, r.Min, draw.Src)
		copy(m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()], n.Pix[n.PixOffset(b.Min.X, y):][:4*b.Dx()])
	}
	return &image.NRGBA{Pix: m.Pix, Stride: m.Stride, Rect: m.Rect}, nil
}

// nextStrip reads the next strip of src, which must start at row next and
// stay within b.
func nextStrip(src pipeline.Source, b image.Rectangle, next int) (image.Image, error) {
	m, err := src.Next()
	if err != nil {
		return nil, err
	}
	if r := m.Bounds(); r.Min.Y != next || r.Max.Y > b.Max.Y || r.Min.X != b.Min.X || r.Max.X != b.Max.X {
		return nil, fmt.Errorf("goimgtools: overlay strip %v does not follow row %d of its bounds %v", r, next, b)
	}
	return m, nil
}

// pieceRows is how many rows of a layer w wide are made ready at a time:
// 256KB of them, so that the buffers for them stay small whatever the
// strips of the image or of the overlay are.
func pieceRows(w int) int { return max(1, pieceBytes/(4*max(w, 1))) }

var pieceBytes = 256 << 10 // a variable for the tests

// ---- a layer read as the image goes ----

type streamLayer struct {
	src    pipeline.Source
	closer io.Closer
	b      image.Rectangle
	look   look
	cur    image.Image
	next   int // the first row src has not given yet
}

// StreamLayer is the overlay src, read strip by strip as the rows are
// asked for: no more of it is held than a strip. It takes over src and
// closer (which may be nil) and closes them with the layer.
func StreamLayer(src pipeline.Source, closer io.Closer, opacity float64, mode int) Layer {
	b := src.Bounds()
	return &streamLayer{src: src, closer: closer, b: b, look: newLook(pipeline.EnvOf(src), opacity, mode), next: b.Min.Y}
}

func (s *streamLayer) Bounds() image.Rectangle { return s.b }

func (s *streamLayer) Rows(y0, y1 int, f func(image.Image, image.Rectangle) error) error {
	for y0 < y1 {
		if s.cur != nil {
			cb := s.cur.Bounds()
			if y0 < cb.Min.Y {
				return errors.New("goimgtools: overlay rows asked for out of order")
			}
			if y0 < cb.Max.Y {
				r := image.Rect(s.b.Min.X, y0, s.b.Max.X, min(y1, cb.Max.Y, y0+pieceRows(s.b.Dx())))
				m, err := s.look.of(s.cur, r, false)
				if err != nil {
					return err
				}
				if err := f(m, r); err != nil {
					return err
				}
				y0 = r.Max.Y
				continue
			}
		}
		m, err := nextStrip(s.src, s.b, s.next)
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			return err
		}
		s.cur, s.next = m, m.Bounds().Max.Y
	}
	return nil
}

func (s *streamLayer) Finish() error {
	s.cur = nil
	for {
		m, err := nextStrip(s.src, s.b, s.next)
		if err == io.EOF {
			if s.next != s.b.Max.Y {
				return io.ErrUnexpectedEOF
			}
			return nil
		}
		if err != nil {
			return err
		}
		s.next = m.Bounds().Max.Y
	}
}

func (s *streamLayer) Close() error {
	s.cur = nil
	s.look.release()
	if s.src == nil {
		return nil // closed before
	}
	err := s.src.Close()
	if s.closer != nil {
		if cerr := s.closer.Close(); err == nil {
			err = cerr
		}
	}
	s.src, s.closer = nil, nil
	return err
}

// ---- a layer held whole ----

type wholeLayer struct {
	m        image.Image
	env      *pipeline.Env
	reserved int64
}

// WholeLayer is the overlay top held whole, as it is, ready to draw in the
// blend mode given (converted to NRGBA for one but BlendOver). It is
// charged to the budget of env.
func WholeLayer(env *pipeline.Env, top image.Image, mode int) (Layer, error) {
	need := pipeline.BandBytes(top, top.Bounds())
	if mode != BlendOver {
		if _, ok := top.(*image.NRGBA); !ok {
			need = 4 * int64(top.Bounds().Dx()) * int64(top.Bounds().Dy())
			if err := env.Budget.Reserve(need, "overlay image"); err != nil {
				return nil, err
			}
			n := image.NewNRGBA(top.Bounds())
			draw.Draw(n, n.Rect, top, n.Rect.Min, draw.Src)
			return &wholeLayer{m: n, env: env, reserved: need}, nil
		}
	}
	if err := env.Budget.Reserve(need, "overlay image"); err != nil {
		return nil, err
	}
	return &wholeLayer{m: top, env: env, reserved: need}, nil
}

// CollectLayer reads the overlay src whole (for an overlay repeated over
// the image), straight into the form it is drawn in: faded by opacity,
// NRGBA for a blend mode other than BlendOver. It closes src and closer.
func CollectLayer(src pipeline.Source, closer io.Closer, opacity float64, mode int) (Layer, error) {
	env := pipeline.EnvOf(src)
	defer func() {
		src.Close()
		if closer != nil {
			closer.Close()
		}
	}()
	b := src.Bounds()
	lk := newLook(env, opacity, mode)
	defer lk.release()
	var (
		spans    *spanLayer
		out      image.Image
		same     bool // out is of the strips' own type
		reserved int64
	)
	fail := func(err error) (Layer, error) {
		env.Budget.Release(reserved)
		if spans != nil {
			spans.Close()
		}
		return nil, err
	}
	if mode == BlendOver {
		var err error
		if spans, err = newSpanLayer(env, b); err != nil {
			return fail(err)
		}
	}
	for next := b.Min.Y; ; {
		s, err := nextStrip(src, b, next)
		if err == io.EOF {
			if out == nil && spans == nil || next != b.Max.Y {
				return fail(io.ErrUnexpectedEOF)
			}
			break
		}
		if err != nil {
			return fail(err)
		}
		if spans != nil {
			ok, err := addSpans(spans, &lk, s)
			if err != nil {
				return fail(err)
			}
			if ok {
				next = s.Bounds().Max.Y
				continue
			}
			if next != b.Min.Y {
				return fail(errors.New("goimgtools: overlay strips of different types"))
			}
			spans.Close() // strips of another type: held as they are
			spans = nil
		}
		if out == nil {
			// Faded, it is RGBA first; for a blend it must be NRGBA.
			_, isN := s.(*image.NRGBA)
			same = !lk.fade && (!lk.nrgba || isN)
			if same {
				reserved = pipeline.BandBytes(s, b)
			} else {
				reserved = 4 * int64(b.Dx()) * int64(b.Dy())
			}
			if err := env.Budget.Reserve(reserved, "overlay image"); err != nil {
				reserved = 0
				return fail(err)
			}
			switch {
			case same:
				out = pipeline.NewBand(s, b)
			case lk.fade:
				out = image.NewRGBA(b)
			default:
				out = image.NewNRGBA(b)
			}
		}
		r := s.Bounds()
		if same {
			pipeline.CopyRows(out, s, r.Min.Y, r.Max.Y)
		} else {
			draw.Draw(out.(draw.Image), r, s, r.Min, draw.Src)
		}
		next = r.Max.Y
	}
	if spans != nil {
		return spans, nil
	}
	if lk.fade {
		m := out.(*image.RGBA)
		lk.scale(m, b)
		if lk.nrgba {
			n, err := toNRGBA(env, m)
			if err != nil {
				return fail(err)
			}
			out = n
		}
	}
	return &wholeLayer{m: out, env: env, reserved: reserved}, nil
}

// addSpans keeps the strip s of an overlay in l, faded as lk says; false when
// its type is not one of those l takes.
func addSpans(l *spanLayer, lk *look, s image.Image) (bool, error) {
	r := s.Bounds()
	if !lk.fade {
		return l.add(s, r)
	}
	for y := r.Min.Y; y < r.Max.Y; {
		p := image.Rect(r.Min.X, y, r.Max.X, min(r.Max.Y, y+spanRows(r.Dx())))
		m, err := lk.of(s, p, false)
		if err != nil {
			return true, err
		}
		if _, err := l.add(m, p); err != nil {
			return true, err
		}
		y = p.Max.Y
	}
	return true, nil
}

// spanRows is how many rows w wide are made ready at a time to be kept in a
// spanLayer: 64KB of them.
func spanRows(w int) int { return max(1, (64<<10)/(4*max(w, 1))) }

func (w *wholeLayer) Bounds() image.Rectangle { return w.m.Bounds() }

func (w *wholeLayer) Rows(_, _ int, f func(image.Image, image.Rectangle) error) error {
	return f(w.m, w.m.Bounds())
}

func (w *wholeLayer) Finish() error { return nil }

func (w *wholeLayer) Close() error {
	w.env.Budget.Release(w.reserved)
	w.reserved, w.m = 0, nil
	return nil
}

// ---- a turned layer ----

type turnedLayer struct {
	t    *turner
	env  *pipeline.Env
	band rgbaBand
	look look
}

// TurnedLayer is the overlay src turned by deg degrees clockwise around
// its point (px, py), the turned picture worked out a run of rows at a
// time as they are asked for (the pixels of RotateOverlay; src is held
// whole, with a transparent pixel around it). It closes src and closer
// once read, and returns where the layer's top-left corner goes when the
// point is to sit at (cx, cy) of the image underneath.
//
// With tile the layer is worked out whole at once, to be repeated.
func TurnedLayer(src pipeline.Source, closer io.Closer, deg, px, py, cx, cy, opacity float64, mode int, tile bool) (Layer, int, int, error) {
	b := src.Bounds()
	return ScaledTurnedLayer(src, closer, b.Dx(), b.Dy(), deg, px, py, cx, cy, opacity, mode, tile)
}

// ScaledTurnedLayer is TurnedLayer of src enlarged to dw × dh (px and py in
// the enlarged pixels; neither side smaller than src's, as the sampling does
// not widen for a reduction): enlarged and turned in one sampling (see
// turner.scaledRows), src held as it is. Of its own size, src is turned as
// TurnedLayer has it.
func ScaledTurnedLayer(src pipeline.Source, closer io.Closer, dw, dh int, deg, px, py, cx, cy, opacity float64, mode int, tile bool) (Layer, int, int, error) {
	env := pipeline.EnvOf(src)
	t, err := newTurner(src, closer, dw, dh, deg, px, py, cx, cy)
	if err != nil {
		return nil, 0, 0, err
	}
	lk := newLook(env, opacity, mode)
	if !tile {
		return &turnedLayer{t: t, env: env, band: rgbaBand{env: env}, look: lk}, t.x0, t.y0, nil
	}
	// Whole: the turned picture, then the padded source let go.
	b := image.Rect(0, 0, t.w, t.h)
	if mode == BlendOver {
		l, err := turnedSpans(t, &lk)
		if err != nil {
			return nil, 0, 0, err
		}
		return l, t.x0, t.y0, nil
	}
	need := 4 * int64(t.w) * int64(t.h)
	if err := env.Budget.Reserve(need, "overlay image"); err != nil {
		t.release()
		return nil, 0, 0, err
	}
	m := image.NewRGBA(b)
	t.fill(m)
	t.release()
	var out image.Image = m
	if lk.fade {
		lk.scale(m, b)
	}
	if lk.nrgba {
		n, err := toNRGBA(env, m)
		if err != nil {
			env.Budget.Release(need)
			return nil, 0, 0, err
		}
		out = n
	}
	return &wholeLayer{m: out, env: env, reserved: need}, t.x0, t.y0, nil
}

// turnedSpans is the turned picture whole, for BlendOver; t is let go.
func turnedSpans(t *turner, lk *look) (*spanLayer, error) {
	defer t.release()
	defer lk.release()
	b := image.Rect(0, 0, t.w, t.h)
	out, err := newSpanLayer(t.env, b)
	if err != nil {
		return nil, err
	}
	band := rgbaBand{env: t.env}
	defer band.release()
	for y := 0; y < b.Max.Y; {
		r := image.Rect(0, y, b.Max.X, min(b.Max.Y, y+spanRows(b.Dx())*(t.env.Helpers()+1)))
		m, err := band.get(r)
		if err == nil {
			clear(m.Pix[:r.Dy()*m.Stride])
			t.fill(m)
			var p image.Image
			if p, err = lk.of(m, r, true); err == nil {
				_, err = out.add(p, r)
			}
		}
		if err != nil {
			out.Close()
			return nil, err
		}
		y = r.Max.Y
	}
	return out, nil
}

func (l *turnedLayer) Bounds() image.Rectangle { return image.Rect(0, 0, l.t.w, l.t.h) }

func (l *turnedLayer) Rows(y0, y1 int, f func(image.Image, image.Rectangle) error) error {
	if l.t.padded == nil {
		return errors.New("goimgtools: turned overlay asked for rows after its last")
	}
	last := y1 >= l.t.h
	for y0 < y1 {
		r := image.Rect(0, y0, l.t.w, min(y1, y0+pieceRows(l.t.w)))
		m, err := l.band.get(r)
		if err != nil {
			return err
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			clear(m.Pix[m.PixOffset(r.Min.X, y):][:4*r.Dx()])
		}
		l.t.fill(m)
		out, err := l.look.of(m, r, true)
		if err != nil {
			return err
		}
		if err := f(out, r); err != nil {
			return err
		}
		y0 = r.Max.Y
	}
	if last {
		// The rows come from the top down, once: after the last, the
		// overlay held for them is let go, not kept until the image ends.
		l.t.release()
		l.band.release()
		l.look.release()
	}
	return nil
}

func (l *turnedLayer) Finish() error { return nil }

func (l *turnedLayer) Close() error {
	l.t.release()
	l.band.release()
	l.look.release()
	return nil
}
