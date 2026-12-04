package gifstream

import (
	"image"
	"image/color"
	"io"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// onScreen returns the first frame as the logical screen shows it
// (goimgtools; gif.Decode returns the frame alone): a frame that covers the
// screen is the stream itself; a smaller one is put at its place, the rest
// transparent, as Pillow reads it and as the first frame of the animation
// is. The strips stay paletted, the rest in the transparent colour; a frame
// of 256 colours without one gives NRGBA strips.
func onScreen(s *stream, w, h int) pipeline.Source {
	screen := image.Rect(0, 0, w, h)
	if s.rect == screen || screen.Empty() {
		return s // an empty screen is the empty frame, as before
	}
	o := &screenSource{s: s, screen: screen, pal: s.palette, ti: -1}
	switch {
	case s.d.hasTransparentIndex:
		o.ti = int(s.d.transparentIndex) // made transparent by openImage
	case len(s.palette) < 256:
		o.pal = append(s.palette[:len(s.palette):len(s.palette)], color.RGBA{})
		o.ti = len(o.pal) - 1
	default:
		for i, c := range s.palette {
			n := color.NRGBAModel.Convert(c).(color.NRGBA)
			o.lut[i] = [4]byte{n.R, n.G, n.B, n.A}
		}
	}
	bpp := int64(1)
	if o.ti < 0 {
		bpp = 4
	}
	o.bpp = int(bpp)
	o.rows = pipeline.StripRows(bpp*int64(w), h)
	return o
}

// screenSource is a frame smaller than the screen, at its place on it.
type screenSource struct {
	s        *stream
	screen   image.Rectangle
	pal      color.Palette
	ti       int          // the transparent index, or -1 for NRGBA strips
	lut      [256][4]byte // NRGBA of each index, for NRGBA strips
	bpp      int
	rows     int // most rows in a strip
	y        int // the next row of the screen
	cur      *image.Paletted
	band     []byte
	reserved int64
	err      error
}

func (o *screenSource) Env() *pipeline.Env      { return o.s.env }
func (o *screenSource) Bounds() image.Rectangle { return o.screen }
func (o *screenSource) Opaque() bool            { return false }

func (o *screenSource) ColorModel() color.Model {
	if o.ti < 0 {
		return color.NRGBAModel
	}
	return o.pal
}

func (o *screenSource) Close() error {
	o.s.env.Budget.Release(o.reserved)
	o.reserved, o.band, o.cur = 0, nil, nil
	return o.s.Close()
}

func (o *screenSource) Next() (image.Image, error) {
	if o.err != nil {
		return nil, o.err
	}
	if o.y >= o.screen.Max.Y {
		return nil, io.EOF
	}
	m, err := o.next()
	if err != nil {
		o.err = err
	}
	return m, err
}

func (o *screenSource) next() (image.Image, error) {
	w, f := o.screen.Dx(), o.s.rect
	in := o.y >= f.Min.Y && o.y < f.Max.Y
	var n int
	if in {
		// The frame's rows, as far as its current strip goes.
		if o.cur == nil || o.y >= o.cur.Rect.Max.Y {
			m, err := o.s.Next()
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			if err != nil {
				return nil, err
			}
			o.cur = m.(*image.Paletted)
		}
		n = min(o.cur.Rect.Max.Y-o.y, o.rows)
	} else {
		// Transparent rows, up to the frame or the end of the screen.
		end := o.screen.Max.Y
		if o.y < f.Min.Y {
			end = f.Min.Y
		}
		n = min(end-o.y, o.rows)
	}
	need := int64(o.bpp*w) * int64(n)
	if int64(len(o.band)) < need {
		o.s.env.Budget.Release(o.reserved)
		o.reserved, o.band = 0, nil
		if err := o.s.env.Budget.Reserve(need, "gif screen strip"); err != nil {
			return nil, err
		}
		o.reserved, o.band = need, make([]byte, need)
	}
	band := o.band[:need]
	if o.ti >= 0 {
		band[0] = byte(o.ti)
		for k := 1; k < len(band); k *= 2 {
			copy(band[k:], band[:k])
		}
	} else {
		clear(band)
	}
	if in {
		for i := 0; i < n; i++ {
			src := o.cur.Pix[o.cur.PixOffset(f.Min.X, o.y+i):][:f.Dx()]
			row := band[i*o.bpp*w:]
			if o.ti >= 0 {
				copy(row[f.Min.X:], src)
				continue
			}
			for x, v := range src {
				copy(row[4*(f.Min.X+x):][:4], o.lut[v][:])
			}
		}
	}
	r := image.Rect(0, o.y, w, o.y+n)
	o.y += n
	if o.y == o.screen.Max.Y && !o.s.done {
		// A frame without rows: its data is checked as gif.Decode does.
		if _, err := o.s.Next(); err != nil && err != io.EOF {
			return nil, err
		}
	}
	if o.ti < 0 {
		return &image.NRGBA{Pix: band, Stride: 4 * w, Rect: r}, nil
	}
	return &image.Paletted{Pix: band, Stride: w, Rect: r, Palette: o.pal}, nil
}
