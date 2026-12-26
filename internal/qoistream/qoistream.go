// Package qoistream reads and writes QOI, the "Quite OK Image" format
// (qoiformat.org): lossless RGB or RGBA, eight bits, as fast to code as a
// row of pixels is to copy. The image is read and written a band of rows
// at a time; writing is the reference encoder's, so its files are those of
// qoi.h and of Pillow.
package qoistream

import (
	"bufio"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"

	"github.com/whhhh1500/goimgtools/pipeline"
)

const (
	opIndex = 0x00
	opDiff  = 0x40
	opLuma  = 0x80
	opRun   = 0xc0
	opRGB   = 0xfe
	opRGBA  = 0xff
	// maxPixels is the reference's bound on the pixels of a file.
	maxPixels = 400_000_000
)

var errFormat = errors.New("goimgtools: qoi: not a valid QOI file")

// Match reports whether head starts a QOI file.
func Match(head []byte) bool { return len(head) >= 4 && string(head[:4]) == "qoif" }

// hash is (3r + 5g + 7b + 11a) mod 64 of the pixel p, its red lowest: each
// product sums two channels at bit 16.
func hash(p uint32) uint32 {
	return ((p&0x00ff00ff)*(3<<16|7) + (p>>8&0x00ff00ff)*(5<<16|11)) >> 16 & 63
}

// stream is a QOI image decoded a band of rows at a time.
type stream struct {
	r        *bufio.Reader
	env      *pipeline.Env
	w, h     int
	channels int
	index    [64]uint32 // pixels, red lowest
	px       uint32
	tmp      [4]uint8 // the bytes of a chunk, read here so that none is allocated for it
	run      int
	band     *image.NRGBA
	n, y     int
	reserved int64
	err      error
}

// Open reads the header of a QOI file from r and returns its image,
// decoded as it is read.
func Open(r io.Reader, env *pipeline.Env) (pipeline.Source, error) {
	if env == nil {
		env = pipeline.NewEnv(0, "")
	}
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReader(r)
	}
	var h [14]byte
	if _, err := io.ReadFull(br, h[:]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	s := &stream{r: br, env: env, w: int(binary.BigEndian.Uint32(h[4:])), h: int(binary.BigEndian.Uint32(h[8:])), channels: int(h[12]), px: 255 << 24}
	if !Match(h[:]) || s.w <= 0 || s.h <= 0 || s.channels != 3 && s.channels != 4 || h[13] > 1 || int64(s.w)*int64(s.h) > maxPixels {
		return nil, errFormat
	}
	s.n = pipeline.StripRows(4*int64(s.w), s.h)
	s.reserved = 4 * int64(s.w) * int64(s.n)
	if err := env.Budget.Reserve(s.reserved, "qoi band"); err != nil {
		return nil, err
	}
	s.band = image.NewNRGBA(image.Rect(0, 0, s.w, s.n))
	return s, nil
}

func (s *stream) Env() *pipeline.Env      { return s.env }
func (s *stream) Bounds() image.Rectangle { return image.Rect(0, 0, s.w, s.h) }
func (s *stream) ColorModel() color.Model { return color.NRGBAModel }

// Opaque reports whether the file stores no alpha.
func (s *stream) Opaque() bool { return s.channels == 3 }

func (s *stream) Close() error {
	if s.reserved != 0 {
		s.env.Budget.Release(s.reserved)
		s.reserved = 0
	}
	if s.err == nil {
		s.err = errors.New("goimgtools: qoi: closed")
	}
	return nil
}

func (s *stream) Next() (image.Image, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.y >= s.h {
		return nil, io.EOF
	}
	n := min(s.n, s.h-s.y)
	b := s.band
	for k := 0; k < n; k++ {
		row := b.Pix[k*b.Stride : k*b.Stride+4*s.w]
		for len(row) > 0 {
			if s.run > 0 {
				k := min(s.run, len(row)/4)
				s.run -= k
				for ; k > 0; k-- {
					binary.LittleEndian.PutUint32(row, s.px)
					row = row[4:]
				}
				continue
			}
			if row = s.buffered(row); len(row) == 0 {
				break
			}
			if s.run > 0 {
				continue
			}
			if err := s.chunk(); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				s.err = err
				return nil, err
			}
			binary.LittleEndian.PutUint32(row, s.px)
			row = row[4:]
		}
	}
	out := &image.NRGBA{Pix: b.Pix[:n*b.Stride], Stride: b.Stride, Rect: image.Rect(0, s.y, s.w, s.y+n)}
	s.y += n
	return out, nil
}

// buffered decodes pixels to row from what is in the reader's buffer, as
// chunk does, until a chunk may not be whole in it or a run begins, and
// returns the rest of the row.
func (s *stream) buffered(row []byte) []byte {
	in, _ := s.r.Peek(s.r.Buffered())
	n, px, index := 0, s.px, &s.index
	for len(row) >= 4 && n+5 <= len(in) {
		c := in[n : n+5 : n+5]
		b1 := uint32(c[0])
		if b1 < opDiff {
			n++
			px = index[b1&63]
			index[hash(px)] = px
			binary.LittleEndian.PutUint32(row, px)
			row = row[4:]
			continue
		}
		switch {
		case b1 < opLuma:
			n++
			px = add(px, b1>>4&3-2, b1>>2&3-2, b1&3-2)
		case b1 < opRun:
			n += 2
			b2 := uint32(c[1])
			vg := b1&0x3f - 32
			px = add(px, vg-8+b2>>4, vg, vg-8+b2&0xf)
		case b1 == opRGB:
			n += 4
			px = px&0xff000000 | binary.LittleEndian.Uint32(c[1:])&0xffffff
		case b1 == opRGBA:
			n += 5
			px = binary.LittleEndian.Uint32(c[1:])
		default:
			n++
			s.run = int(b1 & 0x3f)
		}
		index[hash(px)] = px
		binary.LittleEndian.PutUint32(row, px)
		if row = row[4:]; s.run > 0 {
			break
		}
	}
	s.px = px
	s.r.Discard(n)
	return row
}

// add adds to the red, green and blue of p, each modulo 256.
func add(p, r, g, b uint32) uint32 {
	return p&0xff000000 | (p+r)&0xff | (p+g<<8)&0xff00 | (p+b<<16)&0xff0000
}

// chunk reads the next chunk into px.
func (s *stream) chunk() error {
	c := s.tmp[:1]
	if _, err := io.ReadFull(s.r, c); err != nil {
		return err
	}
	b1 := uint32(c[0])
	switch {
	case b1 == opRGB:
		s.tmp[3] = 0
		if _, err := io.ReadFull(s.r, s.tmp[:3]); err != nil {
			return err
		}
		s.px = s.px&0xff000000 | binary.LittleEndian.Uint32(s.tmp[:])
	case b1 == opRGBA:
		if _, err := io.ReadFull(s.r, s.tmp[:]); err != nil {
			return err
		}
		s.px = binary.LittleEndian.Uint32(s.tmp[:])
	case b1 < opDiff:
		s.px = s.index[b1]
	case b1 < opLuma:
		s.px = add(s.px, b1>>4&3-2, b1>>2&3-2, b1&3-2)
	case b1 < opRun:
		if _, err := io.ReadFull(s.r, c); err != nil {
			return err
		}
		b2 := uint32(c[0])
		vg := b1&0x3f - 32
		s.px = add(s.px, vg-8+b2>>4, vg, vg-8+b2&0xf)
	default:
		s.run = int(b1 & 0x3f)
	}
	s.index[hash(s.px)] = s.px
	return nil
}

// encodeBuffer is the size of the buffer Encode gathers its chunks in
// before writing them: at least the 14 bytes of the header. The tests make
// it small, so that it fills at every kind of chunk.
var encodeBuffer = 64 << 10

// noClose keeps the caller's source open when the band converter closes.
type noClose struct{ pipeline.Source }

func (noClose) Close() error { return nil }

// Encode writes src as QOI: RGB when it is known to be opaque, RGBA
// otherwise, its colour space marked sRGB. src is not closed.
func Encode(w io.Writer, src pipeline.Source) error {
	b := src.Bounds()
	if b.Empty() || int64(b.Dx())*int64(b.Dy()) > maxPixels {
		return errors.New("goimgtools: qoi: an image of 1 to 400 million pixels is needed")
	}
	channels := 4
	if pipeline.IsOpaque(src) {
		channels = 3
	}
	// The chunks are put in out, which is written whenever it has less
	// room left than a pixel can take: the byte of a run and five more.
	out := make([]byte, encodeBuffer)
	copy(out, "qoif")
	binary.BigEndian.PutUint32(out[4:], uint32(b.Dx()))
	binary.BigEndian.PutUint32(out[8:], uint32(b.Dy()))
	out[12], out[13] = byte(channels), 0
	n := 14
	var index [64]uint32 // pixels, red lowest
	prev := uint32(255) << 24
	var solid uint32 // the alpha of a picture written without
	if channels == 3 {
		solid = prev
	}
	run := 0
	left := int64(b.Dx()) * int64(b.Dy())
	rows := pipeline.Map(noClose{src}, func(*image.NRGBA) error { return nil })
	defer rows.Close()
	for {
		m, err := rows.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		s := m.(*image.NRGBA)
		r := s.Rect
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := s.Pix[s.PixOffset(r.Min.X, y):][:4*r.Dx()]
			for x := 0; x < len(row); x += 4 {
				px := binary.LittleEndian.Uint32(row[x:]) | solid
				left--
				if n > len(out)-6 {
					if err := writeAll(w, out[:n]); err != nil {
						return err
					}
					n = 0
				}
				if px == prev {
					run++
					if run == 62 || left == 0 {
						out[n] = opRun | byte(run-1)
						n++
						run = 0
					}
					continue
				}
				if run > 0 {
					out[n] = opRun | byte(run-1)
					n++
					run = 0
				}
				i := hash(px)
				switch {
				case index[i] == px:
					out[n] = opIndex | byte(i)
					n++
				case (px^prev)>>24 != 0:
					index[i] = px
					c := out[n : n+5 : n+5]
					c[0] = opRGBA
					binary.LittleEndian.PutUint32(c[1:], px)
					n += 5
				default:
					index[i] = px
					vr, vg, vb := int8(px-prev), int8(px>>8-prev>>8), int8(px>>16-prev>>16)
					vgr, vgb := vr-vg, vb-vg
					switch {
					case vr > -3 && vr < 2 && vg > -3 && vg < 2 && vb > -3 && vb < 2:
						out[n] = opDiff | byte(vr+2)<<4 | byte(vg+2)<<2 | byte(vb+2)
						n++
					case vgr > -9 && vgr < 8 && vg > -33 && vg < 32 && vgb > -9 && vgb < 8:
						c := out[n : n+2 : n+2]
						c[0], c[1] = opLuma|byte(vg+32), byte(vgr+8)<<4|byte(vgb+8)
						n += 2
					default:
						c := out[n : n+4 : n+4]
						c[0], c[1], c[2], c[3] = opRGB, uint8(px), uint8(px>>8), uint8(px>>16)
						n += 4
					}
				}
				prev = px
			}
		}
	}
	if left != 0 {
		return io.ErrUnexpectedEOF
	}
	if n > len(out)-8 { // the end marker
		if err := writeAll(w, out[:n]); err != nil {
			return err
		}
		n = 0
	}
	n += copy(out[n:], []byte{0, 0, 0, 0, 0, 0, 0, 1})
	return writeAll(w, out[:n])
}

// writeAll writes p to w; a writer that takes less without saying why has
// failed (io.ErrShortWrite).
func writeAll(w io.Writer, p []byte) error {
	n, err := w.Write(p)
	if err == nil && n < len(p) {
		err = io.ErrShortWrite
	}
	return err
}
