package pngstream

import (
	"errors"
	"image"
	"image/color"
	"io"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// fewColours finds out, as the strips of an 8-bit true-colour image come,
// whether it has at most 256 colours, keeping its pixels as indices into a
// table of them. The image can then be written as a palette or as gray,
// the pixels the same: of 619 true-colour PNGs of installed programs 326
// had so few, and those of 64K pixels or more came out 37% smaller. A
// photograph has more within its first rows, and goes on as it was.
type fewColours struct {
	env      *pipeline.Env
	b        image.Rectangle
	premul   bool // the strips are image.RGBA, not image.NRGBA
	raw      [256][4]uint8
	n        int
	tab      [1024]uint16 // open-addressing hash: index in raw + 1
	idx      []uint8      // a row
	rows     int          // rows in spill
	spill    *pipeline.Spill
	reserved int64
}

const (
	// fewStrip is the rows of the strips the indices are read back in.
	fewStrip   = 4
	fewReadBuf = 32 << 10
	// fewAhead is how many rows are looked at before any is kept, so that
	// a photograph takes neither memory nor a temporary file.
	fewAhead = 16
	// fewInMemory is the most pixels whose indices are kept in memory: what
	// is there while the image is coded costs twice its size at the peak.
	fewInMemory = 1 << 20
)

// collectFew reads the strips of pull. When the whole image has at most 256
// colours next is nil; else it yields the image from its first row again.
// Whatever it returns but an error, few is to be closed at the end.
func collectFew(env *pipeline.Env, b image.Rectangle, pull func() (image.Image, error)) (few *fewColours, next func() (image.Image, error), err error) {
	m, err := pull()
	if err != nil {
		return nil, nil, err
	}
	again := func(m image.Image) func() (image.Image, error) {
		return func() (image.Image, error) {
			if m != nil {
				r := m
				m = nil
				return r, nil
			}
			return pull()
		}
	}
	f := &fewColours{env: env, b: b}
	_, f.premul = m.(*image.RGBA)
	r := m.Bounds()
	for y := r.Min.Y; y < min(r.Max.Y, r.Min.Y+fewAhead); y++ {
		if !f.index(f.row(m, y), nil) {
			return f, again(m), nil
		}
	}
	// Nothing is kept yet: without the memory or the place for a temporary
	// file the image is written as it is.
	w := int64(b.Dx())
	need := w + fewReadBuf + 4*fewStrip*w
	if env.Budget.Reserve(need, "png colours") != nil {
		return f, again(m), nil
	}
	f.reserved = need
	f.idx = make([]uint8, w)
	f.spill = pipeline.NewSpill(env)
	n := w * int64(b.Dy())
	if n > fewInMemory {
		n = env.Budget.Limit() + 1 // to disk at once
	}
	f.spill.Expect(n)
	if _, err := f.spill.Write(nil); err != nil {
		f.close()
		return f, again(m), nil
	}
	for {
		r := m.Bounds()
		for y := r.Min.Y; y < r.Max.Y; y++ {
			if !f.index(f.row(m, y), f.idx) {
				if y > r.Min.Y {
					m = m.(interface {
						SubImage(image.Rectangle) image.Image
					}).SubImage(image.Rect(r.Min.X, y, r.Max.X, r.Max.Y))
				}
				return f, f.replay(again(m)), nil
			}
			if _, err := f.spill.Write(f.idx); err != nil {
				f.close()
				return nil, nil, err
			}
			f.rows++
		}
		if m, err = pull(); err == io.EOF {
			break
		} else if err != nil {
			f.close()
			return nil, nil, err
		}
	}
	return f, nil, nil
}

func (f *fewColours) close() {
	if f.spill != nil {
		f.spill.Close()
		f.spill = nil
	}
	f.env.Budget.Release(f.reserved)
	f.reserved = 0
}

// row is row y of strip m, four bytes a pixel; nil when the strip is not of
// the type of the first.
func (f *fewColours) row(m image.Image, y int) []uint8 {
	x0, n := f.b.Min.X, 4*f.b.Dx()
	switch p := m.(type) {
	case *image.RGBA:
		if f.premul {
			return p.Pix[p.PixOffset(x0, y):][:n]
		}
	case *image.NRGBA:
		if !f.premul {
			return p.Pix[p.PixOffset(x0, y):][:n]
		}
	}
	return nil
}

// index looks up the colours of row, adding new ones to the table, and
// puts their indices in idx when it is not nil. It returns false at a
// 257th colour, or when there is no row.
func (f *fewColours) index(row, idx []uint8) bool {
	if row == nil {
		return false
	}
	var prev [4]uint8
	at := -1
	for x := 0; len(row) >= 4; x, row = x+1, row[4:] {
		c := [4]uint8(row)
		if at < 0 || c != prev {
			if at = f.lookup(c); at < 0 {
				return false
			}
			prev = c
		}
		if idx != nil {
			idx[x] = uint8(at)
		}
	}
	return true
}

func (f *fewColours) lookup(c [4]uint8) int {
	h := (uint32(c[0]) | uint32(c[1])<<8 | uint32(c[2])<<16 | uint32(c[3])<<24) * 0x9e3779b1 >> 22
	for {
		v := f.tab[h]
		if v == 0 {
			if f.n == len(f.raw) {
				return -1
			}
			f.raw[f.n] = c
			f.n++
			f.tab[h] = uint16(f.n)
			return f.n - 1
		}
		if f.raw[v-1] == c {
			return int(v - 1)
		}
		h = (h + 1) & 1023
	}
}

// replay yields the rows kept, as the strips they came in were, and then
// what rest yields.
func (f *fewColours) replay(rest func() (image.Image, error)) func() (image.Image, error) {
	if f.rows == 0 {
		f.close()
		return rest
	}
	s := f.source(fewAsRaw)
	return func() (image.Image, error) {
		if s != nil {
			m, err := s.Next()
			if err != io.EOF {
				return m, err
			}
			s = nil
			f.close()
		}
		return rest()
	}
}

// How a fewSource gives the image.
const (
	fewAsRaw     = iota // as it came
	fewAsColour         // image.NRGBA
	fewAsPalette        // image.Paletted
	fewAsGray           // image.Gray
)

// fewSource reads the indices back as strips.
type fewSource struct {
	f      *fewColours
	rd     *pipeline.SeqReader
	y      int // rows given
	out    image.Image
	pix    []uint8
	table  [256][4]uint8 // fewAsRaw, fewAsColour
	one    [256]uint8    // fewAsPalette, fewAsGray
	idx    []uint8
	opaque bool
}

func (f *fewColours) source(as int) *fewSource {
	s := &fewSource{f: f, rd: pipeline.NewSeqReader(f.spill, 0, f.spill.Size(), fewReadBuf), idx: f.idx}
	r := image.Rect(f.b.Min.X, 0, f.b.Max.X, fewStrip)
	cs, opaque, _ := f.colours()
	s.opaque = opaque
	switch as {
	case fewAsRaw:
		s.table = f.raw
		if f.premul {
			m := image.NewRGBA(r)
			s.out, s.pix = m, m.Pix
		} else {
			m := image.NewNRGBA(r)
			s.out, s.pix = m, m.Pix
		}
	case fewAsColour:
		for i, c := range cs {
			s.table[i] = [4]uint8{c.R, c.G, c.B, c.A}
		}
		m := image.NewNRGBA(r)
		s.out, s.pix = m, m.Pix
	case fewAsGray:
		for i, c := range cs {
			s.one[i] = c.R
		}
		m := image.NewGray(r)
		s.out, s.pix = m, m.Pix
	case fewAsPalette:
		// The colours that are not opaque first, as the tRNS chunk ends
		// with the last of them; else as they first appear.
		pal := make(color.Palette, 0, len(cs))
		for _, solid := range []bool{false, true} {
			for i, c := range cs {
				if (c.A == 255) == solid {
					s.one[i] = uint8(len(pal))
					pal = append(pal, c)
				}
			}
		}
		m := image.NewPaletted(r, pal)
		s.out, s.pix = m, m.Pix
	}
	return s
}

// colours are the colours of the table as PNG stores them, and whether all
// are opaque and all gray.
func (f *fewColours) colours() (cs []color.NRGBA, opaque, gray bool) {
	opaque, gray = true, true
	for _, v := range f.raw[:f.n] {
		c := color.NRGBA{R: v[0], G: v[1], B: v[2], A: v[3]}
		if f.premul {
			c = color.NRGBAModel.Convert(color.RGBA(c)).(color.NRGBA)
		}
		cs = append(cs, c)
		opaque = opaque && c.A == 255
		gray = gray && c.R == c.G && c.G == c.B
	}
	return cs, opaque, gray
}

func (s *fewSource) Env() *pipeline.Env      { return s.f.env }
func (s *fewSource) Bounds() image.Rectangle { return s.f.b }
func (s *fewSource) ColorModel() color.Model { return s.out.ColorModel() }
func (s *fewSource) Opaque() bool            { return s.opaque }
func (s *fewSource) Close() error            { return nil }

func (s *fewSource) Next() (image.Image, error) {
	n := min(fewStrip, s.f.rows-s.y)
	if n <= 0 {
		return nil, io.EOF
	}
	w := s.f.b.Dx()
	bpp := len(s.pix) / (fewStrip * w)
	for k := range n {
		if err := s.rd.ReadFull(s.idx); err != nil {
			return nil, err
		}
		out := s.pix[k*w*bpp:][:w*bpp]
		if bpp == 1 {
			for x, v := range s.idx {
				out[x] = s.one[v]
			}
			continue
		}
		for _, v := range s.idx {
			copy(out[:4], s.table[v][:])
			out = out[4:]
		}
	}
	y := s.f.b.Min.Y + s.y
	s.y += n
	r := image.Rect(s.f.b.Min.X, y, s.f.b.Max.X, y+fewStrip)
	m := pipeline.Relabel(s.out, r)
	if n < fewStrip {
		r.Max.Y = y + n
		m = m.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(r)
	}
	return m, nil
}

// encode writes the image to w as a palette, or gray, or as it is where
// that is smaller: a small picture's palette can take more than it saves,
// and a soft shadow is smaller with the filters its colours allow.
func (f *fewColours) encode(w io.Writer, o Options) error {
	o.Reduce = false
	_, opaque, gray := f.colours()
	as := fewAsPalette
	if gray && opaque && f.n > 16 && len(o.ICC) == 0 {
		// (A profile is one of RGB, which a gray PNG must not have.)
		as = fewAsGray
	}
	if o.Level > 7 {
		// The searches of these levels are slow and take memory: where
		// level 7 finds one way smaller by a sixth, only that one is
		// written.
		seven := o
		seven.Level, seven.kept = 7, f.newKept()
		few := &sizedSpill{most: 1<<63 - 1}
		if err := Encode(few, f.source(as), &seven); err != nil {
			return err
		}
		full := &sizedSpill{most: few.n + few.n/6}
		if err := Encode(full, f.source(fewAsColour), &seven); err != nil {
			if full.err == nil {
				return err
			}
			return Encode(w, f.source(as), &o)
		}
		if full.n+full.n/6 < few.n {
			return Encode(w, f.source(fewAsColour), &o)
		}
	} else {
		o.kept = f.newKept()
	}
	few := &sizedSpill{sp: pipeline.NewSpill(f.env), most: 1<<63 - 1}
	defer few.sp.Close()
	if err := Encode(few, f.source(as), &o); err != nil {
		if few.err != nil {
			// No room for it in memory and no temporary file.
			return Encode(w, f.source(as), &o)
		}
		return err
	}
	best := few
	// Given up as soon as it is no smaller.
	full := &sizedSpill{sp: pipeline.NewSpill(f.env), most: few.n - 1}
	defer full.sp.Close()
	if err := Encode(full, f.source(fewAsColour), &o); err == nil {
		best = full
	} else if full.err == nil {
		return err
	}
	_, err := io.Copy(w, io.NewSectionReader(best.sp, 0, best.n))
	return err
}

// newKept is for the streams of level 7 made one after the other of the
// image: the second takes the compressor of the first.
func (f *fewColours) newKept() *zKept {
	return &zKept{blk: int(min(zBlockBytes, (4*int64(f.b.Dx())+1)*int64(f.b.Dy())))}
}

var errLarger = errors.New("goimgtools: png larger than another")

// sizedSpill counts what is written to it, up to most bytes, and keeps it
// in sp when there is one. err is why it stopped.
type sizedSpill struct {
	sp   *pipeline.Spill
	n    int64
	most int64
	err  error
}

func (s *sizedSpill) Write(p []byte) (int, error) {
	if s.err == nil && s.n+int64(len(p)) > s.most {
		s.err = errLarger
	}
	if s.err == nil && s.sp != nil {
		_, s.err = s.sp.Write(p)
	}
	if s.err != nil {
		return 0, s.err
	}
	s.n += int64(len(p))
	return len(p), nil
}
