package ops

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// A Y'CbCr image whose colour is stored once for every 2×2 pixels (4:2:0,
// what a camera's JPEG is) and whose sides are even is turned as it is,
// without its colours being worked out: each 2×2 block, its four Y' and its
// Cb and Cr, is one pixel of eight bytes of an image of half the size,
// which Orient turns like any other (its store then holds 2 bytes a pixel
// of the image where RGBA takes 4), and the blocks are laid out again
// afterwards, their four Y' in the places the turn gives them. The result
// is Y'CbCr again: a JPEG written from it has the colour samples of the
// one read, moved.

// turnsPlanes reports whether first, the first strip of an image of bounds
// b, says the image can be turned block by block.
func turnsPlanes(first image.Image, b image.Rectangle) bool {
	y, ok := first.(*image.YCbCr)
	return ok && y.SubsampleRatio == image.YCbCrSubsampleRatio420 &&
		b.Min.X >= 0 && b.Min.Y >= 0 && b.Min.X%2 == 0 && b.Min.Y%2 == 0 && b.Dx()%2 == 0 && b.Dy()%2 == 0 && b.Dx() > 0 && b.Dy() > 0
}

// pending is a source of which the first strip has been read.
type pending struct {
	pipeline.Source
	first image.Image
}

func (p *pending) Env() *pipeline.Env { return pipeline.EnvOf(p.Source) }
func (p *pending) Opaque() bool       { return pipeline.IsOpaque(p.Source) }

func (p *pending) Next() (image.Image, error) {
	if m := p.first; m != nil {
		p.first = nil
		return m, nil
	}
	return p.Source.Next()
}

// blocks hands a 4:2:0 image on as its 2×2 blocks: strips of half the size
// whose pixels are the eight bytes Y'00 Y'10 Y'01 Y'11 Cb Cr 0 0 (held in an
// NRGBA64, which is eight bytes a pixel).
type blocks struct {
	src      pipeline.Source
	env      *pipeline.Env
	rect     image.Rectangle // of the blocks
	band     *image.NRGBA64
	reserved int64
	// top is the upper Y' row of a block of which a strip held only that
	// (keep, when there is one).
	top, keep []uint8
}

func (p *blocks) Env() *pipeline.Env      { return p.env }
func (p *blocks) Bounds() image.Rectangle { return p.rect }
func (p *blocks) ColorModel() color.Model { return color.NRGBA64Model }
func (p *blocks) Opaque() bool            { return true }

func (p *blocks) Close() error {
	p.env.Budget.Release(p.reserved)
	p.reserved, p.band = 0, nil
	return p.src.Close()
}

func (p *blocks) Next() (image.Image, error) {
	sb := p.src.Bounds()
	w := sb.Dx() / 2
	for {
		s, err := p.src.Next()
		if err != nil {
			return nil, err
		}
		y, ok := s.(*image.YCbCr)
		r := s.Bounds()
		if !ok || y.SubsampleRatio != image.YCbCrSubsampleRatio420 || r.Min.X != sb.Min.X || r.Dx() != sb.Dx() || (r.Min.Y%2 != 0) != (p.top != nil) {
			return nil, errors.New("goimgtools: a strip of the image is not the 4:2:0 its first one was")
		}
		// The rows of blocks this strip completes: one with the row kept
		// of the strip before, when that ended in the middle of a block.
		first := r.Min.Y &^ 1
		h := (r.Max.Y - first) / 2
		if p.band == nil || p.band.Rect.Dy() < h {
			p.env.Budget.Release(p.reserved)
			p.reserved, p.band = 0, nil
			need := 8*int64(w)*int64(max(h, 1)) + 2*int64(w)
			if err := p.env.Budget.Reserve(need, "rotation blocks"); err != nil {
				return nil, err
			}
			p.reserved, p.band = need, image.NewNRGBA64(image.Rect(0, 0, w, max(h, 1)))
			if p.keep == nil {
				p.keep = make([]uint8, 2*w)
			}
		}
		top := (first - sb.Min.Y) / 2
		out := &image.NRGBA64{Pix: p.band.Pix[:8*w*h], Stride: 8 * w, Rect: image.Rect(0, top, w, top+h)}
		for j := 0; j < h; j++ {
			row := first + 2*j
			y0 := p.top
			if row >= r.Min.Y {
				y0 = y.Y[y.YOffset(r.Min.X, row):][:2*w]
			}
			y1 := y.Y[y.YOffset(r.Min.X, row+1):][:2*w]
			c := y.COffset(r.Min.X, row+1)
			cb, cr := y.Cb[c:][:w], y.Cr[c:][:w]
			d := out.Pix[8*w*j:][:8*w]
			for i := 0; i < w; i++ {
				v := uint64(binary.LittleEndian.Uint16(y0[2*i:])) | uint64(binary.LittleEndian.Uint16(y1[2*i:]))<<16 | uint64(cb[i])<<32 | uint64(cr[i])<<40
				binary.LittleEndian.PutUint64(d[8*i:], v)
			}
		}
		p.top = nil
		if r.Max.Y%2 != 0 {
			// The upper row of a block whose lower row the next strip has.
			p.top = p.keep
			copy(p.top, y.Y[y.YOffset(r.Min.X, r.Max.Y-1):][:2*w])
		}
		if h > 0 {
			return out, nil
		}
	}
}

// unblocked lays the turned blocks out as a 4:2:0 image again.
type unblocked struct {
	inner pipeline.Source // the blocks, turned
	env   *pipeline.Env
	rect  image.Rectangle
	// at[k] is which of a block's four Y' (0 to 3, as blocks stores them)
	// is at place k of the turned block.
	at       [4]uint8
	band     *image.YCbCr
	reserved int64
}

// newUnblocked is the image of the blocks inner, which were turned by o.
func newUnblocked(inner pipeline.Source, env *pipeline.Env, o Orientation) *unblocked {
	b := inner.Bounds()
	u := &unblocked{inner: inner, env: env, rect: image.Rect(0, 0, 2*b.Dx(), 2*b.Dy())}
	for sy := 0; sy < 2; sy++ {
		for sx := 0; sx < 2; sx++ {
			// As Orientation says: the transpose, then the mirrors.
			dx, dy := sx, sy
			if o.Swap {
				dx, dy = dy, dx
			}
			if o.MirrorX {
				dx = 1 - dx
			}
			if o.MirrorY {
				dy = 1 - dy
			}
			u.at[2*dy+dx] = uint8(2*sy + sx)
		}
	}
	return u
}

func (u *unblocked) Env() *pipeline.Env      { return u.env }
func (u *unblocked) Bounds() image.Rectangle { return u.rect }
func (u *unblocked) ColorModel() color.Model { return color.YCbCrModel }
func (u *unblocked) Opaque() bool            { return true }

func (u *unblocked) Close() error {
	u.env.Budget.Release(u.reserved)
	u.reserved, u.band = 0, nil
	return u.inner.Close()
}

func (u *unblocked) Next() (image.Image, error) {
	m, err := u.inner.Next()
	if err != nil {
		return nil, err
	}
	s, ok := m.(*image.NRGBA64)
	if !ok {
		return nil, errors.New("goimgtools: the turned blocks changed their type")
	}
	r := s.Rect
	w, h := r.Dx(), r.Dy()
	if u.band == nil || u.band.Rect.Dy() < 2*h {
		u.env.Budget.Release(u.reserved)
		u.reserved, u.band = 0, nil
		need := 6 * int64(w) * int64(h)
		if err := u.env.Budget.Reserve(need, "rotation strip"); err != nil {
			return nil, err
		}
		u.reserved, u.band = need, image.NewYCbCr(image.Rect(0, 0, 2*w, 2*h), image.YCbCrSubsampleRatio420)
	}
	out := &image.YCbCr{
		Y: u.band.Y[:4*w*h], Cb: u.band.Cb[:w*h], Cr: u.band.Cr[:w*h],
		YStride: 2 * w, CStride: w, SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect: image.Rect(0, 2*r.Min.Y, 2*w, 2*r.Max.Y),
	}
	a := u.at
	for j := 0; j < h; j++ {
		src := s.Pix[s.PixOffset(r.Min.X, r.Min.Y+j):][:8*w]
		y0, y1 := out.Y[4*w*j:][:2*w], out.Y[4*w*j+2*w:][:2*w]
		cb, cr := out.Cb[w*j:][:w], out.Cr[w*j:][:w]
		s0, s1, s2, s3 := 8*uint(a[0]), 8*uint(a[1]), 8*uint(a[2]), 8*uint(a[3])
		for i := 0; i < w; i++ {
			v := binary.LittleEndian.Uint64(src[8*i:])
			binary.LittleEndian.PutUint16(y0[2*i:], uint16(uint8(v>>s0))|uint16(uint8(v>>s1))<<8)
			binary.LittleEndian.PutUint16(y1[2*i:], uint16(uint8(v>>s2))|uint16(uint8(v>>s3))<<8)
			cb[i], cr[i] = uint8(v>>32), uint8(v>>40)
		}
	}
	return out, nil
}
