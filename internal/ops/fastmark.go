package ops

import (
	"image"
	"image/color"
	"io"

	"github.com/whhhh1500/goimgtools/internal/watermark"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// fastMark is Watermark for the fast mark: rows marked as they come, from
// the source's own strips where those are 8-bit colours as they are. With
// helpers the columns are shared out, which gives the same bytes.
type fastMark struct {
	src      pipeline.Source // hands out converted strips of raw
	raw      *stripSource
	env      *pipeline.Env
	w, h     int
	opaque   bool
	parts    []*watermark.FastPart
	out      image.NRGBA
	n, y     int // rows per strip handed out, rows handed out
	have     int // rows given to the parts
	pix      []uint8
	stride   int
	left     int // rows left of the source's strip, from pix on
	reserved int64
}

// stripSource hands out the strip it holds, for pipeline.Map to convert.
type stripSource struct {
	pipeline.Source
	strip image.Image
}

func (s *stripSource) Next() (image.Image, error) { return s.strip, nil }

func newFastMark(src pipeline.Source, payload []byte, k watermark.Key, strength float64) (*fastMark, error) {
	b := src.Bounds()
	raw := &stripSource{Source: src}
	f := &fastMark{raw: raw, src: pipeline.Map(raw, func(*image.NRGBA) error { return nil }),
		env: pipeline.EnvOf(src), w: b.Dx(), h: b.Dy(), opaque: pipeline.IsOpaque(src)}
	// Strips of 16 rows, as the JPEG encoder takes them, where that is not
	// much.
	f.n = pipeline.StripRows(int64(f.w)*4, f.h)
	if f.n < 16 && f.w <= 8<<10 {
		f.n = min(16, f.h)
	}
	// Parts of at least 1024 columns.
	parts := max(1, min(f.env.Helpers()+1, f.w>>10, 16))
	need := int64(f.n) * 4 * int64(f.w)
	at := func(i int) int { return i * f.w / parts &^ 127 }
	need += int64(parts) * watermark.FastPartBytes(f.w/parts+128)
	if err := f.env.Budget.Reserve(need, "rows to mark"); err != nil {
		return nil, err
	}
	f.reserved = need
	m, err := watermark.NewFastMarker(payload, k, strength, f.w, f.h)
	if err != nil {
		f.env.Budget.Release(need)
		return nil, err
	}
	for i := range parts {
		x1 := f.w
		if i < parts-1 {
			x1 = at(i + 1)
		}
		f.parts = append(f.parts, m.Part(at(i), x1))
	}
	f.out = image.NRGBA{Pix: make([]uint8, f.n*4*f.w), Stride: 4 * f.w}
	return f, nil
}

func (f *fastMark) Env() *pipeline.Env      { return f.env }
func (f *fastMark) Bounds() image.Rectangle { return f.raw.Bounds() }
func (f *fastMark) ColorModel() color.Model { return color.NRGBAModel }
func (f *fastMark) Opaque() bool            { return f.opaque }

func (f *fastMark) Close() error {
	f.env.Budget.Release(f.reserved)
	f.reserved, f.parts, f.out.Pix, f.pix, f.left = 0, nil, nil, nil, 0
	return f.src.Close()
}

// load takes the source's next strip.
func (f *fastMark) load() error {
	s, err := f.raw.Source.Next()
	if err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	b := s.Bounds()
	f.left = b.Dy()
	switch p := s.(type) {
	case *image.NRGBA:
		f.pix, f.stride = p.Pix[p.PixOffset(b.Min.X, b.Min.Y):], p.Stride
		return nil
	case *image.RGBA:
		// Multiplied by an alpha of one, the colours are as they are.
		if f.opaque {
			f.pix, f.stride = p.Pix[p.PixOffset(b.Min.X, b.Min.Y):], p.Stride
			return nil
		}
	}
	f.raw.strip = s
	c, err := f.src.Next()
	if err != nil {
		return err
	}
	n := c.(*image.NRGBA)
	f.pix, f.stride = n.Pix, n.Stride
	return nil
}

func (f *fastMark) Next() (image.Image, error) {
	if f.y >= f.h {
		return nil, io.EOF
	}
	y0, y1 := f.y, min(f.y+f.n, f.h)
	for need := min(f.h, y1+watermark.FastRows); ; {
		n := need - f.have
		if n > 0 && f.left == 0 {
			if err := f.load(); err != nil {
				return nil, err
			}
		}
		n = min(n, f.left)
		f.env.Parallel(len(f.parts), func(i int) {
			f.parts[i].Rows(f.pix, f.stride, n, f.out.Pix, f.out.Stride, y0, y1)
		})
		if n > 0 {
			f.have += n
			if f.left -= n; f.left > 0 {
				f.pix = f.pix[n*f.stride:]
			}
		}
		if f.have == need {
			break
		}
	}
	b := f.raw.Bounds()
	out := f.out
	out.Pix = out.Pix[:(y1-y0)*out.Stride]
	out.Rect = image.Rect(b.Min.X, b.Min.Y+y0, b.Max.X, b.Min.Y+y1)
	if f.y = y1; f.y == f.h {
		// Let the source finish (a decoder verifies its input at the end).
		for {
			_, err := f.raw.Source.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
		}
	}
	return &out, nil
}
