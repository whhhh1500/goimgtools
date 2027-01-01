// Package ops holds the streaming pixel operations other than scaling:
// crop, flatten onto a background colour, and overlay (watermark).
package ops

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"

	"github.com/whhhh1500/goimgtools/internal/pixels"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// rgbaBand is a reusable RGBA strip buffer charged to the budget.
type rgbaBand struct {
	env      *pipeline.Env
	band     *image.RGBA
	nband    *image.NRGBA
	reserved int64
}

// get returns an RGBA strip covering r, reusing the buffer.
func (b *rgbaBand) get(r image.Rectangle) (*image.RGBA, error) {
	if b.band == nil || b.band.Rect.Dy() < r.Dy() {
		b.release()
		rows := max(r.Dy(), 16)
		need := int64(r.Dx()) * 4 * int64(rows)
		if err := b.env.Budget.Reserve(need, "strip buffer"); err != nil {
			return nil, err
		}
		b.reserved = need
		b.band = image.NewRGBA(image.Rect(r.Min.X, 0, r.Max.X, rows))
	}
	return pipeline.Relabel(b.band, r).(*image.RGBA), nil
}

// getNRGBA is get for an NRGBA strip.
func (b *rgbaBand) getNRGBA(r image.Rectangle) (*image.NRGBA, error) {
	if b.nband == nil || b.nband.Rect.Dy() < r.Dy() {
		b.release()
		rows := max(r.Dy(), 16)
		need := int64(r.Dx()) * 4 * int64(rows)
		if err := b.env.Budget.Reserve(need, "strip buffer"); err != nil {
			return nil, err
		}
		b.reserved = need
		b.nband = image.NewNRGBA(image.Rect(r.Min.X, 0, r.Max.X, rows))
	}
	return pipeline.Relabel(b.nband, r).(*image.NRGBA), nil
}

func (b *rgbaBand) release() {
	if b.reserved != 0 {
		b.env.Budget.Release(b.reserved)
		b.reserved = 0
	}
	b.band, b.nband = nil, nil
}

// ---- crop ----

type crop struct {
	src      pipeline.Source
	env      *pipeline.Env
	rect     image.Rectangle
	last     image.Image
	reserved int64
	done     bool // the last strip is out
	drained  bool // and the source at its end
}

// Crop keeps rect, given relative to the top-left corner of src. The result
// has its own origin at (0,0)-relative coordinates of rect within src.
func Crop(src pipeline.Source, left, top, width, height int) (pipeline.Source, error) {
	b := src.Bounds()
	r := image.Rect(left, top, left+width, top+height).Add(b.Min)
	if width <= 0 || height <= 0 || !r.In(b) {
		return nil, errors.New("goimgtools: extract area is outside the image")
	}
	return &crop{src: src, env: pipeline.EnvOf(src), rect: r}, nil
}

func (c *crop) Env() *pipeline.Env      { return c.env }
func (c *crop) Bounds() image.Rectangle { return c.rect }
func (c *crop) ColorModel() color.Model { return c.src.ColorModel() }
func (c *crop) Opaque() bool            { return pipeline.IsOpaque(c.src) }

func (c *crop) Close() error {
	if c.reserved != 0 {
		c.env.Budget.Release(c.reserved)
		c.reserved = 0
	}
	return c.src.Close()
}

func (c *crop) Next() (image.Image, error) {
	if c.done {
		if !c.drained {
			if err := c.drain(); err != nil {
				return nil, err
			}
		}
		return nil, io.EOF
	}
	for {
		s, err := c.src.Next()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		sb := s.Bounds()
		in := sb.Intersect(c.rect)
		if in.Empty() {
			continue
		}
		final := sb.Max.Y >= c.rect.Max.Y
		sub, ok := s.(interface {
			SubImage(image.Rectangle) image.Image
		})
		var out image.Image
		early := final && sb.Max.Y < c.src.Bounds().Max.Y
		if ok && !early {
			out = sub.SubImage(in)
		} else {
			// The strip must outlive the Next calls that drain the source.
			if c.reserved == 0 {
				need := pipeline.BandBytes(s, in)
				if err := c.env.Budget.Reserve(need, "crop strip"); err != nil {
					return nil, err
				}
				c.reserved = need
			}
			out = pipeline.NewBand(s, in)
			pipeline.CopyRows(out, s, in.Min.Y, in.Max.Y)
		}
		if early {
			// Let the decoder verify the rest of its input. (After its last
			// strip it has, and out, a part of that, is only valid until
			// the source is called again.)
			if err := c.drain(); err != nil {
				return nil, err
			}
		}
		c.done = final
		return out, nil
	}
}

// drain reads the source to its end.
func (c *crop) drain() error {
	for {
		if _, err := c.src.Next(); err == io.EOF {
			c.drained = true
			return nil
		} else if err != nil {
			return err
		}
	}
}

// ---- flatten ----

type flatten struct {
	src  pipeline.Source
	env  *pipeline.Env
	bg   *image.Uniform
	ink  [3]uint8 // the background in 8 bits
	band rgbaBand
}

// Flatten composites src over the background colour, removing transparency.
// A source known to be opaque is returned unchanged. Colours not
// multiplied by alpha (image.NRGBA) are flattened as libvips flattens them
// (sharp's flatten, and its JPEG of an image with transparency, over
// black): (colour*alpha + background*(255-alpha)) / 255, the fraction
// dropped.
func Flatten(src pipeline.Source, bg color.Color) pipeline.Source {
	if pipeline.IsOpaque(src) {
		return src
	}
	env := pipeline.EnvOf(src)
	r, g, b, _ := bg.RGBA()
	opaque := color.RGBA64{uint16(r), uint16(g), uint16(b), 0xffff}
	return &flatten{src: src, env: env, bg: image.NewUniform(opaque), band: rgbaBand{env: env},
		ink: [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}}
}

func (f *flatten) Env() *pipeline.Env      { return f.env }
func (f *flatten) Bounds() image.Rectangle { return f.src.Bounds() }
func (f *flatten) ColorModel() color.Model { return color.RGBAModel }
func (f *flatten) Opaque() bool            { return true }
func (f *flatten) Close() error            { f.band.release(); return f.src.Close() }

func (f *flatten) Next() (image.Image, error) {
	s, err := f.src.Next()
	if err != nil {
		return nil, err
	}
	r := s.Bounds()
	out, err := f.band.get(r)
	if err != nil {
		return nil, err
	}
	if n, ok := s.(*image.NRGBA); ok {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			p := n.Pix[(y-r.Min.Y)*n.Stride : (y-r.Min.Y)*n.Stride+4*r.Dx()]
			pixels.Flatten(out.Pix[(y-r.Min.Y)*out.Stride:], p, f.ink)
		}
		return out, nil
	}
	draw.Draw(out, r, f.bg, image.Point{}, draw.Src)
	draw.Draw(out, r, s, r.Min, draw.Over)
	return out, nil
}

// ---- overlay ----

type overlay struct {
	src      pipeline.Source
	env      *pipeline.Env
	layer    Layer
	at       image.Rectangle // where the layer lands, in src coordinates
	band     rgbaBand
	reserved int64
	// stepX and stepY, when positive, repeat the layer that far apart over
	// the whole image, with one copy at "at".
	stepX, stepY int
	// mode is the blend mode (see blend.go); for one but BlendOver, the
	// layer gives *image.NRGBA rows.
	mode int
	// base keeps the strip in a mode that consumes the image (start).
	base *image.RGBA
	done bool // the layer is finished
	// passYCbCr: YCbCr strips the overlay does not reach go on as they
	// are, and the others are handed out in bands of 16 rows (PassYCbCr),
	// read through rows from row y.
	passYCbCr bool
	rows      *pipeline.RowReader
	y         int
	// piece is what put draws, for draw: a function made for each copy of a
	// repeated layer took more memory than the layer.
	piece struct {
		out, base *image.RGBA
		in        image.Rectangle
		off       image.Point // from src coordinates to the layer's
	}
	draw func(m image.Image, r image.Rectangle) error
}

// Overlay draws top over src with its top-left corner at (x, y) relative to
// src's top-left corner, in the blend mode given (BlendOver and the others
// of blend.go). top is held in memory whole (it is charged to the budget).
// Parts of top that fall outside src are clipped. The result is RGBA.
func Overlay(src pipeline.Source, top image.Image, x, y, mode int) (pipeline.Source, error) {
	if !ValidBlend(mode) {
		return nil, errors.New("goimgtools: unknown blend mode")
	}
	l, err := WholeLayer(pipeline.EnvOf(src), top, mode)
	if err != nil {
		return nil, err
	}
	return OverlayLayer(src, l, x, y, mode)
}

// OverlayLayer is Overlay of a Layer, which it takes over: it is closed
// with the result, or at once on an error.
func OverlayLayer(src pipeline.Source, l Layer, x, y, mode int) (pipeline.Source, error) {
	if !ValidBlend(mode) {
		l.Close()
		return nil, errors.New("goimgtools: unknown blend mode")
	}
	env := pipeline.EnvOf(src)
	b, lb := src.Bounds(), l.Bounds()
	at := lb.Sub(lb.Min).Add(b.Min).Add(image.Pt(x, y))
	return &overlay{src: src, env: env, layer: l, at: at, band: rgbaBand{env: env}, mode: mode}, nil
}

// put draws the part in of the copy of the layer at "at" over base into
// out, from the rows of the layer it is given.
func (o *overlay) put(out, base *image.RGBA, in, at image.Rectangle) error {
	p := &o.piece
	p.out, p.base, p.in, p.off = out, base, in, o.layer.Bounds().Min.Sub(at.Min)
	if o.draw == nil {
		o.draw = o.drawRows
	}
	return o.layer.Rows(in.Min.Y+p.off.Y, in.Max.Y+p.off.Y, o.draw)
}

// drawRows draws the rows r of the layer, held in m, where they are in
// o.piece.
func (o *overlay) drawRows(m image.Image, r image.Rectangle) error {
	out, in, off := o.piece.out, o.piece.in, o.piece.off
	part := in.Intersect(r.Sub(off))
	if part.Empty() {
		return nil
	}
	sp := part.Min.Add(off)
	if o.mode != BlendOver {
		// The arithmetic of a blend mode is a hundred times that of a copy:
		// with helpers, the rows are shared out (each pixel depends on
		// itself alone).
		top := m.(*image.NRGBA)
		parts := min(o.env.Helpers()+1, part.Dy(), part.Dx()*part.Dy()>>14)
		if parts <= 1 {
			drawBlend(out, o.piece.base, part, top, sp, o.mode)
			return nil
		}
		o.env.Parallel(parts, func(k int) {
			r := part
			r.Min.Y, r.Max.Y = part.Min.Y+k*part.Dy()/parts, part.Min.Y+(k+1)*part.Dy()/parts
			drawBlend(out, o.piece.base, r, top, sp.Add(image.Pt(0, r.Min.Y-part.Min.Y)), o.mode)
		})
		return nil
	}
	n := 4 * part.Dx()
	switch t := m.(type) {
	case *image.RGBA:
		for y := range part.Dy() {
			i, j := out.PixOffset(part.Min.X, part.Min.Y+y), t.PixOffset(sp.X, sp.Y+y)
			pixels.Over(out.Pix[i:i+n], t.Pix[j:j+n])
		}
	case *image.NRGBA:
		for y := range part.Dy() {
			i, j := out.PixOffset(part.Min.X, part.Min.Y+y), t.PixOffset(sp.X, sp.Y+y)
			pixels.OverNRGBA(out.Pix[i:i+n], t.Pix[j:j+n])
		}
	default:
		draw.Draw(out, part, m, sp, draw.Over)
	}
	return nil
}

// putAll draws the layer over base into out, which holds the rows r, or
// each of its copies.
func (o *overlay) putAll(out, base *image.RGBA, r image.Rectangle) error {
	if o.stepX == 0 {
		if in := r.Intersect(o.at); !in.Empty() {
			return o.put(out, base, in, o.at)
		}
		return nil
	}
	w, h := o.at.Dx(), o.at.Dy()
	// The copies whose rows and columns reach into the rows.
	j0, j1 := floorDiv(r.Min.Y-o.at.Min.Y-h+1+o.stepY-1, o.stepY), floorDiv(r.Max.Y-1-o.at.Min.Y, o.stepY)
	i0, i1 := floorDiv(r.Min.X-o.at.Min.X-w+1+o.stepX-1, o.stepX), floorDiv(r.Max.X-1-o.at.Min.X, o.stepX)
	for j := j0; j <= j1; j++ {
		for i := i0; i <= i1; i++ {
			at := o.at.Add(image.Pt(i*o.stepX, j*o.stepY))
			if in := r.Intersect(at); !in.Empty() {
				if err := o.put(out, base, in, at); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// start fills out with the strip s, or, in a mode that consumes the image
// where the overlay is not, with transparency, the strip then kept in base
// for the parts the overlay covers.
func (o *overlay) start(out *image.RGBA, s image.Image, r image.Rectangle) (*image.RGBA, error) {
	if s != image.Image(out) { // nextAligned has it in out already
		draw.Draw(out, r, s, r.Min, draw.Src)
	}
	if !consumes(o.mode) {
		return out, nil
	}
	if o.base == nil || len(o.base.Pix) < len(out.Pix) {
		need := int64(len(out.Pix))
		if err := o.env.Budget.Reserve(need, "overlay strip"); err != nil {
			return nil, err
		}
		o.reserved += need
		o.base = &image.RGBA{Pix: make([]byte, len(out.Pix))}
	}
	base := &image.RGBA{Pix: o.base.Pix[:len(out.Pix)], Stride: out.Stride, Rect: out.Rect}
	copy(base.Pix, out.Pix)
	clear(out.Pix)
	return base, nil
}

// OverlayTiled is Overlay with top repeated over the whole image: one copy
// has its top-left corner at (x, y) and the others follow every
// top-width + gapX pixels across and top-height + gapY pixels down, in all
// directions. A gap may be negative (copies overlap) as long as the step
// stays positive.
func OverlayTiled(src pipeline.Source, top image.Image, x, y, gapX, gapY, mode int) (pipeline.Source, error) {
	if !ValidBlend(mode) {
		return nil, errors.New("goimgtools: unknown blend mode")
	}
	if top.Bounds().Dx()+gapX < 1 || top.Bounds().Dy()+gapY < 1 {
		return nil, errors.New("goimgtools: tile gap leaves no room between copies")
	}
	l, err := WholeLayer(pipeline.EnvOf(src), top, mode)
	if err != nil {
		return nil, err
	}
	return OverlayLayerTiled(src, l, x, y, gapX, gapY, mode)
}

// OverlayLayerTiled is OverlayTiled of a Layer held whole (WholeLayer,
// CollectLayer, or TurnedLayer with tile), which it takes over.
func OverlayLayerTiled(src pipeline.Source, l Layer, x, y, gapX, gapY, mode int) (pipeline.Source, error) {
	stepX, stepY := l.Bounds().Dx()+gapX, l.Bounds().Dy()+gapY
	if stepX < 1 || stepY < 1 {
		l.Close()
		return nil, errors.New("goimgtools: tile gap leaves no room between copies")
	}
	s, err := OverlayLayer(src, l, x, y, mode)
	if err != nil {
		return nil, err
	}
	o := s.(*overlay)
	o.stepX, o.stepY = stepX, stepY
	return o, nil
}

// Fade returns top as RGBA with the opacity of every pixel multiplied by f
// (0 to 1). (Composite fades the rows it draws instead, see look; this is
// what they are tested against.)
func Fade(top image.Image, f float64) *image.RGBA {
	b := top.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, top, b.Min, draw.Src)
	k := uint32(float64(f*255) + 0.5)
	for i, v := range out.Pix {
		out.Pix[i] = uint8((uint32(v)*k + 127) / 255)
	}
	return out
}

// floorDiv is a / b rounded down (b > 0).
func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

// PassYCbCr lets the YCbCr strips the overlay does not reach go on as they
// are, for an encoder that takes YCbCr (the other strips are RGBA, as
// ever). Without it every strip becomes RGBA. The RGBA strips of the source
// must be the overlay's to draw on, as those of a JPEG decoder after
// ConvertRows are, and of an overlay over it.
func (o *overlay) PassYCbCr() { o.passYCbCr = true }

// LargestStrip is what 16 rows of RGBA take, for a stage that copies the
// strips and gets YCbCr first (see pipeline.Async).
func (o *overlay) LargestStrip() int {
	if !o.passYCbCr {
		return 0
	}
	return 4 * 16 * o.src.Bounds().Dx()
}

func (o *overlay) Env() *pipeline.Env      { return o.env }
func (o *overlay) Bounds() image.Rectangle { return o.src.Bounds() }
func (o *overlay) ColorModel() color.Model { return color.RGBAModel }
func (o *overlay) Opaque() bool            { return pipeline.IsOpaque(o.src) }

func (o *overlay) Close() error {
	o.band.release()
	if o.reserved != 0 {
		o.env.Budget.Release(o.reserved)
		o.reserved = 0
	}
	lerr := o.layer.Close()
	if err := o.src.Close(); err != nil {
		return err
	}
	return lerr
}

func (o *overlay) Next() (image.Image, error) {
	if o.passYCbCr {
		return o.nextAligned()
	}
	s, err := o.src.Next()
	if err == io.EOF && !o.done {
		o.done = true
		if lerr := o.layer.Finish(); lerr != nil {
			return nil, fmt.Errorf("overlay: %w", lerr)
		}
	}
	if err != nil {
		return nil, err
	}
	r := s.Bounds()
	if o.stepX == 0 && r.Intersect(o.at).Empty() && !consumes(o.mode) {
		if _, ok := s.(*image.RGBA); ok {
			return s, nil
		}
	}
	out, err := o.band.get(r)
	if err != nil {
		return nil, err
	}
	base, err := o.start(out, s, r)
	if err != nil {
		return nil, err
	}
	if err := o.putAll(out, base, r); err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}
	return out, nil
}

// nextAligned is Next for PassYCbCr: a strip the overlay does not reach
// goes on as it is when it is YCbCr, or RGBA in bands of 16 rows from the
// top. On such RGBA bands the overlay is drawn where they are; other rows
// are first put together in one, so that an encoder working in bands of 16
// rows takes them as they are instead of copying them once more.
func (o *overlay) nextAligned() (image.Image, error) {
	b := o.src.Bounds()
	if o.rows == nil {
		o.rows, o.y = pipeline.NewRowReader(o.src), b.Min.Y
	}
	if o.y >= b.Max.Y {
		if err := o.rows.Drain(); err != nil {
			return nil, err
		}
		if !o.done {
			o.done = true
			if err := o.layer.Finish(); err != nil {
				return nil, fmt.Errorf("overlay: %w", err)
			}
		}
		return nil, io.EOF
	}
	s, err := o.rows.Row(o.y)
	if err != nil {
		return nil, err
	}
	sb := s.Bounds()
	y0 := o.y
	y1 := min(b.Min.Y+((y0-b.Min.Y)/16+1)*16, b.Max.Y)
	aligned := sb.Min.Y == y0 && ((sb.Max.Y-b.Min.Y)%16 == 0 || sb.Max.Y == b.Max.Y)
	clears := consumes(o.mode)
	if o.stepX == 0 && sb.Min.Y == y0 && sb.Intersect(o.at).Empty() && !clears {
		_, isYCbCr := s.(*image.YCbCr)
		if _, isRGBA := s.(*image.RGBA); isYCbCr || isRGBA && aligned {
			o.y = sb.Max.Y
			return s, nil
		}
	}
	r := image.Rect(b.Min.X, y0, b.Max.X, y1)
	var out *image.RGBA
	if m, ok := s.(*image.RGBA); ok && (y0-b.Min.Y)%16 == 0 && sb.Max.Y >= y1 {
		// Its next rows, 16 at a time however many it has: the stage after
		// may copy what it is given.
		i := (y0 - sb.Min.Y) * m.Stride
		out = &image.RGBA{Pix: m.Pix[i : i+(y1-y0)*m.Stride], Stride: m.Stride, Rect: r}
	} else {
		if out, err = o.band.get(r); err != nil {
			return nil, err
		}
		for y := y0; y < y1; {
			if y > y0 {
				if s, err = o.rows.Row(y); err != nil {
					return nil, err
				}
			}
			e := min(y1, s.Bounds().Max.Y)
			draw.Draw(out, image.Rect(b.Min.X, y, b.Max.X, e), s, image.Pt(b.Min.X, y), draw.Src)
			y = e
		}
	}
	base := out
	if clears {
		if base, err = o.start(out, out, r); err != nil {
			return nil, err
		}
	}
	if err := o.putAll(out, base, r); err != nil {
		return nil, fmt.Errorf("overlay: %w", err)
	}
	o.y = y1
	return out, nil
}
