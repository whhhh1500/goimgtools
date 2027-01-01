package ops

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"

	"github.com/whhhh1500/goimgtools/internal/pixels"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// Orientation is one of the eight ways to turn or mirror an image: an
// optional transpose (x and y swapped), then an optional left-right mirror,
// then an optional top-bottom mirror.
type Orientation struct {
	Swap, MirrorX, MirrorY bool
}

var (
	Upright   = Orientation{}
	Flop      = Orientation{MirrorX: true}             // mirror left-right
	Flip      = Orientation{MirrorY: true}             // mirror top-bottom
	Rotate90  = Orientation{Swap: true, MirrorX: true} // clockwise
	Rotate180 = Orientation{MirrorX: true, MirrorY: true}
	Rotate270 = Orientation{Swap: true, MirrorY: true}
)

// FromExif returns what must be done to the stored pixels of an image with
// EXIF orientation v (1 to 8) to show it upright.
func FromExif(v int) Orientation {
	switch v {
	case 2:
		return Flop
	case 3:
		return Rotate180
	case 4:
		return Flip
	case 5:
		return Orientation{Swap: true}
	case 6:
		return Rotate90
	case 7:
		return Orientation{Swap: true, MirrorX: true, MirrorY: true}
	case 8:
		return Rotate270
	}
	return Upright
}

// Then returns the orientation equal to applying o and then p.
func (o Orientation) Then(p Orientation) Orientation {
	mx, my := o.MirrorX, o.MirrorY
	if p.Swap { // a transpose turns a left-right mirror into a top-bottom one
		mx, my = my, mx
	}
	return Orientation{Swap: o.Swap != p.Swap, MirrorX: mx != p.MirrorX, MirrorY: my != p.MirrorY}
}

// Size returns the size of a w × h image after o.
func (o Orientation) Size(w, h int) (int, int) {
	if o.Swap {
		return h, w
	}
	return w, h
}

// Orient returns src turned by o. Nothing is read until the first Next.
// Orienting an Orient result that has not started combines the two.
//
// A left-right mirror alone streams row by row. Every other orientation
// needs the last rows first, so the pixels are stored in a pipeline.Scratch (a
// temporary file when they do not fit in the memory budget) and read back
// in the new order. YCbCr and other planar strips become RGBA.
func Orient(src pipeline.Source, o Orientation) pipeline.Source {
	if l, ok := src.(*oriented); ok && l.out == nil && l.err == nil {
		src, o = l.src, l.o.Then(o)
	}
	if o == Upright {
		return src
	}
	b := src.Bounds()
	w, h := o.Size(b.Dx(), b.Dy())
	return &oriented{src: src, env: pipeline.EnvOf(src), o: o, rect: image.Rect(0, 0, w, h)}
}

type oriented struct {
	src  pipeline.Source
	env  *pipeline.Env
	o    Orientation
	rect image.Rectangle
	out  pipeline.Source // set by the first Next
	err  error
}

func (l *oriented) Env() *pipeline.Env      { return l.env }
func (l *oriented) Bounds() image.Rectangle { return l.rect }
func (l *oriented) Opaque() bool            { return pipeline.IsOpaque(l.src) }

func (l *oriented) ColorModel() color.Model {
	if l.out != nil {
		return l.out.ColorModel()
	}
	return l.src.ColorModel()
}

func (l *oriented) Close() error {
	if l.err == nil {
		l.err = errors.New("goimgtools: source closed")
	}
	if l.out != nil {
		return l.out.Close()
	}
	return l.src.Close()
}

func (l *oriented) Next() (image.Image, error) {
	if l.err != nil {
		return nil, l.err
	}
	if l.out == nil {
		// The first strip says what the image is made of.
		first, err := l.src.Next()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF // an image has rows
			}
			l.err = err
			return nil, err
		}
		var src pipeline.Source = &pending{Source: l.src, first: first}
		rect := l.rect
		// (Not for a left-right mirror alone, which stores nothing and is
		// as soon done on RGBA.)
		planes := l.o != Flop && turnsPlanes(first, l.src.Bounds())
		if planes {
			// 4:2:0: turned as 2×2 blocks (orientycc.go).
			b := l.src.Bounds()
			src = &blocks{src: src, env: l.env, rect: image.Rect(0, 0, b.Dx()/2, b.Dy()/2)}
			rect = image.Rect(0, 0, l.rect.Dx()/2, l.rect.Dy()/2)
		}
		p := &pixSource{src: src, env: l.env, band: rgbaBand{env: l.env}}
		if l.o == Flop {
			l.out = &mirror{src: p, env: l.env}
		} else {
			l.out = &turned{src: p, env: l.env, o: l.o, rect: rect}
		}
		if planes {
			l.out = newUnblocked(l.out, l.env, l.o)
		}
	}
	m, err := l.out.Next()
	if err != nil {
		l.err = err
	}
	return m, err
}

// pixSource passes strips through, converting those whose pixels are not
// stored side by side (YCbCr, ...) to RGBA.
type pixSource struct {
	src  pipeline.Source
	env  *pipeline.Env
	band rgbaBand
}

func (p *pixSource) Env() *pipeline.Env      { return p.env }
func (p *pixSource) Bounds() image.Rectangle { return p.src.Bounds() }
func (p *pixSource) ColorModel() color.Model { return p.src.ColorModel() }
func (p *pixSource) Opaque() bool            { return pipeline.IsOpaque(p.src) }
func (p *pixSource) Close() error            { p.band.release(); return p.src.Close() }

func (p *pixSource) Next() (image.Image, error) {
	s, err := p.src.Next()
	if err != nil {
		return nil, err
	}
	if _, _, _, _, ok := pipeline.Pix(s); ok {
		return s, nil
	}
	r := s.Bounds()
	out, err := p.band.get(r)
	if err != nil {
		return nil, err
	}
	draw.Draw(out, r, s, r.Min, draw.Src)
	return out, nil
}

// reverse copies the n pixels of src into dst in the opposite order.
func reverse(dst, src []uint8, n, bpp int) {
	switch bpp {
	case 1:
		for i := 0; i < n; i++ {
			dst[i] = src[n-1-i]
		}
	case 4:
		pixels.Reverse(dst[:4*n], src[:4*n])
	case 8:
		s, d := src[:8*n], dst[:8*n]
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint64(d[8*i:], binary.LittleEndian.Uint64(s[8*(n-1-i):]))
		}
	default:
		for i := 0; i < n; i++ {
			copy(dst[i*bpp:(i+1)*bpp], src[(n-1-i)*bpp:(n-i)*bpp])
		}
	}
}

// transpose writes k rows of sw pixels, stride bytes apart in src, into dst
// with x and y swapped. They are the rows i0 to i0+k of a round of n, and
// dst holds the round as sw rows of n pixels: row x is the column x of the
// round, or the column sw-1-x with mirrorY, its pixels in the opposite
// order with mirrorX.
func transpose(dst, src []uint8, stride, sw, i0, k, n, bpp int, mirrorX, mirrorY bool) {
	// A few columns at a time, so that each row of src is read along and
	// not one pixel of every row in turn.
	const tile = 16
	for x0 := 0; x0 < sw; x0 += tile {
		x1 := min(x0+tile, sw)
		i := i0
		if bpp == 4 && x1-x0 == tile {
			// Eight rows at once, where the processor can.
			const m = pixels.TransposeRows
			for ; i+m <= i0+k; i += m {
				s0, sstride := (i-i0)*stride+4*x0, stride
				j, dy, dstride := i, x0, 4*n
				if mirrorX {
					s0, sstride, j = s0+(m-1)*stride, -stride, n-i-m
				}
				if mirrorY {
					dy, dstride = sw-1-x0, -dstride
				}
				if pixels.Transpose(dst, src, 4*(dy*n+j), s0, dstride, sstride, tile) != tile {
					break
				}
			}
		}
		for ; i < i0+k; i++ {
			j := i
			if mirrorX {
				j = n - 1 - i
			}
			s := src[(i-i0)*stride+x0*bpp : (i-i0)*stride+x1*bpp]
			switch bpp {
			case 4:
				for x := x0; x < x1; x++ {
					dy := x
					if mirrorY {
						dy = sw - 1 - x
					}
					d := dst[(dy*n+j)*4:][:4:4]
					p := s[(x-x0)*4:][:4:4]
					d[0], d[1], d[2], d[3] = p[0], p[1], p[2], p[3]
				}
			case 1:
				for x := x0; x < x1; x++ {
					dy := x
					if mirrorY {
						dy = sw - 1 - x
					}
					dst[dy*n+j] = s[x-x0]
				}
			case 8:
				for x := x0; x < x1; x++ {
					dy := x
					if mirrorY {
						dy = sw - 1 - x
					}
					binary.LittleEndian.PutUint64(dst[(dy*n+j)*8:], binary.LittleEndian.Uint64(s[(x-x0)*8:]))
				}
			default:
				for x := x0; x < x1; x++ {
					dy := x
					if mirrorY {
						dy = sw - 1 - x
					}
					copy(dst[(dy*n+j)*bpp:(dy*n+j+1)*bpp], s[(x-x0)*bpp:(x-x0+1)*bpp])
				}
			}
		}
	}
}

// mirror reverses every row, strip by strip.
type mirror struct {
	src      *pixSource
	env      *pipeline.Env
	band     image.Image
	reserved int64
}

func (m *mirror) Env() *pipeline.Env { return m.env }
func (m *mirror) Bounds() image.Rectangle {
	b := m.src.Bounds()
	return image.Rect(0, 0, b.Dx(), b.Dy())
}
func (m *mirror) ColorModel() color.Model { return m.src.ColorModel() }
func (m *mirror) Opaque() bool            { return m.src.Opaque() }

func (m *mirror) Close() error {
	m.env.Budget.Release(m.reserved)
	m.reserved, m.band = 0, nil
	return m.src.Close()
}

func (m *mirror) Next() (image.Image, error) {
	s, err := m.src.Next()
	if err != nil {
		return nil, err
	}
	r := s.Bounds()
	if m.band == nil || m.band.Bounds().Dy() < r.Dy() {
		m.env.Budget.Release(m.reserved)
		m.reserved, m.band = 0, nil
		full := image.Rect(0, 0, r.Dx(), r.Dy())
		need := pipeline.BandBytes(s, full)
		if err := m.env.Budget.Reserve(need, "mirror strip"); err != nil {
			return nil, err
		}
		m.reserved, m.band = need, pipeline.NewBand(s, full)
	}
	// Like every turn, the result has its origin at (0, 0).
	top := r.Min.Y - m.src.Bounds().Min.Y
	out := pipeline.Relabel(m.band, image.Rect(0, top, r.Dx(), top+r.Dy()))
	if p, ok := out.(*image.Paletted); ok {
		p.Palette = s.(*image.Paletted).Palette
	}
	sp, ss, bpp, sr, _ := pipeline.Pix(s)
	dp, ds, _, _, _ := pipeline.Pix(out)
	w := r.Dx()
	for y := 0; y < r.Dy(); y++ {
		so := (r.Min.Y+y-sr.Min.Y)*ss + (r.Min.X-sr.Min.X)*bpp
		reverse(dp[y*ds:y*ds+w*bpp], sp[so:so+w*bpp], w, bpp)
	}
	return out, nil
}

// turned stores the whole image, already in its new arrangement, and then
// hands it out in strips.
type turned struct {
	src      *pixSource
	env      *pipeline.Env
	o        Orientation
	rect     image.Rectangle // of the result
	sc       *pipeline.Scratch
	band     image.Image
	bpp      int
	n        int // rows per output strip
	rows     int // source rows per round of writes to the store
	y        int // next output row
	reserved int64
	// A transposed image is stored as it comes: each round of source rows
	// as one block, the rows of the result that wide (the columns the round
	// fills), one after the other; a strip of the result is put together
	// from the blocks.
	blocks []turnBlock
	tmp    []uint8 // the rows of a strip in one block
}

// turnBlock is a block of a transposed image in the store: the columns
// [dx, dx+w) of every row of the result, at off.
type turnBlock struct {
	off   int64
	dx, w int
}

func (t *turned) Env() *pipeline.Env      { return t.env }
func (t *turned) Bounds() image.Rectangle { return t.rect }
func (t *turned) ColorModel() color.Model { return t.src.ColorModel() }
func (t *turned) Opaque() bool            { return t.src.Opaque() }

func (t *turned) Close() error {
	if t.sc != nil {
		t.sc.Close()
		t.sc = nil
	}
	t.env.Budget.Release(t.reserved)
	t.reserved, t.band = 0, nil
	return t.src.Close()
}

// load reads every strip of the source into the Scratch, each pixel at the
// place it has in the result.
func (t *turned) load() error {
	sb := t.src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	dw := t.rect.Dx()
	var (
		buf    []uint8 // the source rows of one round of writes, as they are stored
		blkOff int64   // transposed: where the next block goes
		rows   int     // rows buf can hold
		have   int     // rows in buf
		y0     int     // source row of buf[0], relative to sb.Min.Y
		bpp    int
		proto  image.Image
		bufRes int64
	)
	defer func() { t.env.Budget.Release(bufRes) }()
	// flush writes the collected source rows [y0, y0+have) to their place.
	flush := func() error {
		if have == 0 {
			return nil
		}
		if !t.o.Swap {
			// Whole rows, already mirrored and in the order of the result
			// (see where they are collected): the round goes in one piece
			// to where it came in the source, so the store is written from
			// its start to its end. (Every row written at its place in the
			// result, the last row of the store first, took twice the time
			// on disk: 0.39s for a flip of 24 megapixels, 0.21s like this.)
			round := buf[:have*sw*bpp]
			if t.o.MirrorY {
				round = buf[(rows-have)*sw*bpp : rows*sw*bpp]
			}
			if _, err := t.sc.WriteAt(round, int64(y0)*int64(sw)*int64(bpp)); err != nil {
				return err
			}
			y0, have = y0+have, 0
			return nil
		}
		// Transposed: source column x becomes result row x (or its mirror),
		// and the collected rows are a run of consecutive pixels in it. The
		// runs of all the rows make one block, written in one piece (a write
		// for every row took most of the time of a quarter turn).
		dx := y0
		if t.o.MirrorX {
			dx = sh - y0 - have
		}
		if _, err := t.sc.WriteAt(buf[:sw*have*bpp], blkOff); err != nil {
			return err
		}
		t.blocks = append(t.blocks, turnBlock{off: blkOff, dx: dx, w: have})
		blkOff += int64(sw) * int64(have) * int64(bpp)
		y0, have = y0+have, 0
		return nil
	}
	for {
		s, err := t.src.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		pix, stride, b, sr, _ := pipeline.Pix(s)
		if proto == nil {
			proto, bpp, t.bpp = s, b, b
			// The output strip is reserved before the store is made, so
			// the store takes memory only if both still fit.
			t.n = pipeline.StripRows(int64(dw)*int64(bpp), t.rect.Dy())
			need := pipeline.BandBytes(s, image.Rect(0, 0, dw, t.n))
			if err := t.env.Budget.Reserve(need, "rotation strip"); err != nil {
				return err
			}
			t.reserved = need
			if t.sc, err = pipeline.NewScratch(t.env, int64(sw)*int64(sh)*int64(bpp)); err != nil {
				return err
			}
			// Source rows are collected, in the arrangement of the result,
			// before they are written. A few rows do, except for a
			// transposed image on disk: a strip of the result is read from
			// every block, in runs as long as the rows collected, so there
			// it is as many as a sixteenth of the limit holds, at most 2MB:
			// fewer, longer reads. (Measured on a quarter turn of 24
			// megapixels: 4MB 0.26s, 2MB 0.28s, 1MB 0.32s, 512KB 0.46s,
			// 256KB 0.70s. A flip takes 0.21s from 256KB to 4MB.)
			rowBytes := int64(sw) * int64(bpp)
			room := int64(256 << 10)
			if t.o.Swap && t.sc.OnDisk() {
				room = min(2<<20, t.env.Budget.Limit()/16)
			}
			rows = int(max(1, min(int64(sh), room/rowBytes)))
			t.rows = rows
			bufRes = rowBytes * int64(rows)
			// Transposed: the rows of an output strip in one block (held
			// until Close).
			var tmpRes int64
			if t.o.Swap {
				tmpRes = int64(t.n) * int64(rows) * int64(bpp)
			}
			if err := t.env.Budget.Reserve(bufRes+tmpRes, "rotation buffer"); err != nil {
				bufRes = 0
				return err
			}
			t.reserved += tmpRes
			buf = make([]uint8, rowBytes*int64(rows))
			if t.o.Swap {
				t.tmp = make([]uint8, tmpRes)
			}
		} else if b != bpp {
			return errors.New("goimgtools: source changed pixel type")
		}
		if p, ok := s.(*image.Paletted); ok {
			proto = p // the palette may grow; keep the latest
		}
		r := s.Bounds()
		if t.o.Swap {
			// Transposed straight into the block of the round, as many rows
			// of the strip at a time as the round still takes.
			for y := r.Min.Y; y < r.Max.Y; {
				n := min(rows, sh-y0) // the rows of this round
				if n <= 0 {
					return io.ErrUnexpectedEOF // more rows than the source said
				}
				k := min(r.Max.Y-y, n-have)
				so := (y-sr.Min.Y)*stride + (r.Min.X-sr.Min.X)*bpp
				transpose(buf, pix[so:], stride, sw, have, k, n, bpp, t.o.MirrorX, t.o.MirrorY)
				y += k
				if have += k; have == n {
					if err := flush(); err != nil {
						return err
					}
				}
			}
			continue
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			so := (y-sr.Min.Y)*stride + (r.Min.X-sr.Min.X)*bpp
			// Not transposed, a row goes into the round where the result
			// has it: from the end backwards for a top-bottom mirror.
			slot := have
			if t.o.MirrorY {
				slot = rows - 1 - have
			}
			if t.o.MirrorX {
				reverse(buf[slot*sw*bpp:(slot+1)*sw*bpp], pix[so:so+sw*bpp], sw, bpp)
			} else {
				copy(buf[slot*sw*bpp:], pix[so:so+sw*bpp])
			}
			if have++; have == rows {
				if err := flush(); err != nil {
					return err
				}
			}
		}
	}
	if proto == nil || y0+have != sh {
		return io.ErrUnexpectedEOF
	}
	if err := flush(); err != nil {
		return err
	}
	t.band = pipeline.NewBand(proto, image.Rect(0, 0, dw, t.n))
	return nil
}

func (t *turned) Next() (image.Image, error) {
	if t.sc == nil {
		if err := t.load(); err != nil {
			return nil, err
		}
	}
	if t.y >= t.rect.Dy() {
		return nil, io.EOF
	}
	y1 := min(t.y+t.n, t.rect.Dy())
	out := pipeline.Relabel(t.band, image.Rect(0, t.y, t.rect.Dx(), y1))
	pix, stride, bpp, _, _ := pipeline.Pix(out)
	rowBytes := t.rect.Dx() * bpp
	if t.o.Swap {
		// From each block, its columns of these rows.
		n := y1 - t.y
		for _, b := range t.blocks {
			seg := t.tmp[:n*b.w*bpp]
			if _, err := t.sc.ReadAt(seg, b.off+int64(t.y)*int64(b.w)*int64(bpp)); err != nil {
				return nil, err
			}
			for i := 0; i < n; i++ {
				copy(pix[i*stride+b.dx*bpp:], seg[i*b.w*bpp:(i+1)*b.w*bpp])
			}
		}
	} else if t.o.MirrorY {
		// The rounds are in the store in the order they came, each with its
		// rows in the order of the result: the result takes the rounds from
		// the last to the first.
		sh := t.rect.Dy()
		for y := t.y; y < y1; {
			sy := sh - 1 - y               // the source row of y
			r0 := sy - sy%t.rows           // the first source row of its round
			last := min(r0+t.rows, sh) - 1 // the round's last source row, stored first
			n := min(y1-y, sy-r0+1)        // rows of the result left in the round
			off := int64(r0+last-sy) * int64(rowBytes)
			if stride == rowBytes {
				if _, err := t.sc.ReadAt(pix[(y-t.y)*stride:][:n*rowBytes], off); err != nil {
					return nil, err
				}
			} else {
				for i := 0; i < n; i++ {
					if _, err := t.sc.ReadAt(pix[(y+i-t.y)*stride:][:rowBytes], off+int64(i)*int64(rowBytes)); err != nil {
						return nil, err
					}
				}
			}
			y += n
		}
	} else if stride == rowBytes {
		if _, err := t.sc.ReadAt(pix[:(y1-t.y)*rowBytes], int64(t.y)*int64(rowBytes)); err != nil {
			return nil, err
		}
	} else {
		for y := t.y; y < y1; y++ {
			if _, err := t.sc.ReadAt(pix[(y-t.y)*stride:][:rowBytes], int64(y)*int64(rowBytes)); err != nil {
				return nil, err
			}
		}
	}
	t.y = y1
	return out, nil
}
