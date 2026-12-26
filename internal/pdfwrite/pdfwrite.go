// Package pdfwrite writes an image as a PDF document of one page, as large
// as the image is at its resolution (72 dots per inch when it records
// none): losslessly (Flate, rows filtered as PNG filters them) or as a JPEG
// (DCT), its transparency as a soft mask, its colour profile with it. The
// document is written as the image is read; only the soft mask waits in
// working storage until the colours are done.
package pdfwrite

import (
	"bufio"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"strconv"

	"github.com/whhhh1500/goimgtools/internal/gflate"
	"github.com/whhhh1500/goimgtools/internal/jpegstream"
	"github.com/whhhh1500/goimgtools/internal/ops"
	"github.com/whhhh1500/goimgtools/internal/pixels"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// Options are the settings of a document.
type Options struct {
	// Quality, 1 to 100, stores the picture as a JPEG of that quality; 0
	// stores it without loss.
	Quality int
	// Density is the image's resolution in pixels per inch; 0 is 72.
	Density float64
	// ICC is the colour profile of the image's colours.
	ICC []byte
	// Subsampling is the chroma subsampling of a JPEG picture (jpegstream's).
	Subsampling int
}

// counter counts what it writes.
type counter struct {
	w   *bufio.Writer
	n   int64
	err error
}

func (c *counter) Write(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.w.Write(p)
	c.n += int64(n)
	c.err = err
	return n, err
}

func (c *counter) printf(format string, a ...any) { fmt.Fprintf(c, format, a...) }

// num writes a number as PDF wants it: no exponent.
func num(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// noClose keeps the caller's source open.
type noClose struct{ pipeline.Source }

func (noClose) Close() error { return nil }

// opaqueNoClose is noClose for a source of no transparency (grey).
type opaqueNoClose struct{ pipeline.Source }

func (opaqueNoClose) Close() error { return nil }
func (opaqueNoClose) Opaque() bool { return true }

// Encode writes src as a PDF document of one page. src is not closed.
func Encode(w io.Writer, src pipeline.Source, o *Options) error {
	d := NewDocument(w)
	if err := d.AddPage(src, o); err != nil {
		return err
	}
	return d.Close()
}

// Document is a PDF document written a page at a time.
type Document struct {
	c       *counter
	offsets []int64
	kids    []int
	next    int // the next object's number
}

// The catalog and the tree of pages are objects 1 and 2; the tree is
// written last, when its pages are known.
const (
	catalog = 1
	pages   = 2
)

// NewDocument starts a document on w.
func NewDocument(w io.Writer) *Document {
	d := &Document{c: &counter{w: bufio.NewWriterSize(w, 64<<10)}, next: 3}
	d.c.printf("%%PDF-1.4\n%%\xe2\xe3\xcf\xd3\n")
	d.obj(catalog)
	d.c.printf("<< /Type /Catalog /Pages %d 0 R >>\nendobj\n", pages)
	return d
}

func (d *Document) obj(n int) {
	for len(d.offsets) < n {
		d.offsets = append(d.offsets, 0)
	}
	d.offsets[n-1] = d.c.n
	d.c.printf("%d 0 obj\n", n)
}

func (d *Document) alloc() int { d.next++; return d.next - 1 }

// AddPage writes a page of src, as large as it is at its resolution. src
// is not closed.
func (d *Document) AddPage(src pipeline.Source, o *Options) error {
	if o == nil {
		o = &Options{}
	}
	b := src.Bounds()
	if b.Empty() {
		return errors.New("goimgtools: pdf: an empty image")
	}
	if o.Quality < 0 || o.Quality > 100 {
		return fmt.Errorf("goimgtools: pdf: quality must be 0 to 100, got %d", o.Quality)
	}
	env := pipeline.EnvOf(src)
	m := src.ColorModel()
	grey := m == color.GrayModel || m == color.Gray16Model
	alpha := !pipeline.IsOpaque(src) && !grey
	// The compressors: about a megabyte each (compress/flate's tables); and
	// the rows the filters try, 28 bytes a pixel at most.
	need := int64(1)<<20 + 32*int64(b.Dx())
	if alpha {
		need += 1 << 20
	}
	if err := env.Budget.Reserve(need, "pdf compressor"); err != nil {
		return err
	}
	defer env.Budget.Release(need)
	picture, pictureLen, mask, maskLen, space, channels := d.head(b.Dx(), b.Dy(), grey, alpha, o.ICC, o.Density)
	c := d.c
	// The picture.
	d.obj(picture)
	c.printf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 ", b.Dx(), b.Dy(), space)
	if o.Quality > 0 {
		c.printf("/Filter /DCTDecode ")
	} else {
		c.printf("/Filter /FlateDecode /DecodeParms << /Predictor 15 /Colors %d /BitsPerComponent 8 /Columns %d >> ", channels, b.Dx())
	}
	if alpha {
		c.printf("/SMask %d 0 R ", mask)
	}
	c.printf("/Length %d 0 R >>\nstream\n", pictureLen)
	start := c.n
	// The soft mask is made as the colours are read, kept aside.
	var sp *pipeline.Spill
	var maskZ *gflate.Zlib
	var maskRows *rowFilter
	if alpha {
		sp = pipeline.NewSpill(env)
		defer sp.Close()
		maskZ = gflate.NewZlib(sp)
		maskRows = newRowFilter(b.Dx(), 1)
	}
	var err error
	if o.Quality > 0 {
		err = encodeJPEG(c, src, o, grey, maskZ, maskRows)
	} else {
		err = encodeFlate(c, src, grey, maskZ, maskRows)
	}
	if err != nil {
		return err
	}
	if c.err != nil {
		return c.err
	}
	length := c.n - start
	c.printf("\nendstream\nendobj\n")
	d.obj(pictureLen)
	c.printf("%d\nendobj\n", length)
	if alpha {
		if err := maskZ.Close(); err != nil {
			return err
		}
		d.obj(mask)
		c.printf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode /DecodeParms << /Predictor 15 /Colors 1 /BitsPerComponent 8 /Columns %d >> /Length %d 0 R >>\nstream\n",
			b.Dx(), b.Dy(), b.Dx(), maskLen)
		start := c.n
		if _, err := io.Copy(c, io.NewSectionReader(sp, 0, sp.Size())); err != nil {
			return err
		}
		length := c.n - start
		c.printf("\nendstream\nendobj\n")
		d.obj(maskLen)
		c.printf("%d\nendobj\n", length)
	}
	return c.err
}

// head writes what comes before a page's picture: the page, its contents
// and the picture's colour profile; and returns the objects of the picture
// and its soft mask (alpha) and the picture's colour space.
func (d *Document) head(w, h int, grey, alpha bool, icc []byte, density float64) (picture, pictureLen, mask, maskLen int, space string, channels int) {
	// A profile of other channels than the picture's (an RGB one on what
	// was made grey) is left out: a reader could not apply it.
	if len(icc) >= 20 && (string(icc[16:20]) == "GRAY") != grey {
		icc = nil
	}
	c := d.c
	page, contents := d.alloc(), d.alloc()
	picture, pictureLen = d.alloc(), d.alloc()
	var profile int
	if alpha {
		mask, maskLen = d.alloc(), d.alloc()
	}
	if len(icc) > 0 {
		profile = d.alloc()
	}
	d.kids = append(d.kids, page)
	dpi := density
	if !(dpi > 0) {
		dpi = 72
	}
	pw, ph := float64(w)*72/dpi, float64(h)*72/dpi
	// Acrobat's largest page is 14400 units (200 inches): a larger one is
	// made smaller, the picture keeping all its pixels.
	if big := max(pw, ph); big > 14400 {
		pw, ph = float64(pw*14400)/big, float64(ph*14400)/big
	}
	d.obj(page)
	c.printf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s] /Resources << /XObject << /Im0 %d 0 R >> /ProcSet [/PDF /ImageC /ImageB] >> /Contents %d 0 R >>\nendobj\n",
		pages, num(pw), num(ph), picture, contents)
	draw := fmt.Sprintf("q %s 0 0 %s 0 0 cm /Im0 Do Q\n", num(pw), num(ph))
	d.obj(contents)
	c.printf("<< /Length %d >>\nstream\n%sendstream\nendobj\n", len(draw), draw)
	channels = 3
	space = "/DeviceRGB"
	if grey {
		channels, space = 1, "/DeviceGray"
	}
	if len(icc) > 0 {
		d.obj(profile)
		var zb bufferWriter
		zw := gflate.NewZlib(&zb)
		zw.Write(icc)
		zw.Close()
		c.printf("<< /N %d /Alternate %s /Filter /FlateDecode /Length %d >>\nstream\n", channels, space, len(zb.b))
		c.Write(zb.b)
		c.printf("\nendstream\nendobj\n")
		space = fmt.Sprintf("[/ICCBased %d 0 R]", profile)
	}
	return picture, pictureLen, mask, maskLen, space, channels
}

// AddJPEG writes a page whose picture is a JPEG as it is, all of r: w x h
// pixels of grey or YCbCr (see ScanJPEG), with the colour profile icc, at
// density pixels per inch (0: 72).
func (d *Document) AddJPEG(r io.Reader, w, h int, grey bool, icc []byte, density float64) error {
	picture, pictureLen, _, _, space, _ := d.head(w, h, grey, false, icc, density)
	c := d.c
	d.obj(picture)
	c.printf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode /Length %d 0 R >>\nstream\n",
		w, h, space, pictureLen)
	start := c.n
	if _, err := io.Copy(c, r); err != nil {
		return err
	}
	if c.err != nil {
		return c.err
	}
	length := c.n - start
	c.printf("\nendstream\nendobj\n")
	d.obj(pictureLen)
	c.printf("%d\nendobj\n", length)
	return c.err
}

// ScanJPEG reads a JPEG up to its frame header and reports whether a PDF
// reader can take it as it is: Huffman coded, baseline, extended or
// progressive, 8 bits, of one component (grey) or three (YCbCr: not an
// Adobe file that says its three are RGB).
func ScanJPEG(r io.Reader) (w, h int, grey, ok bool) {
	br := bufio.NewReaderSize(r, 4096)
	var m [2]byte
	if _, err := io.ReadFull(br, m[:]); err != nil || m != [2]byte{0xff, 0xd8} {
		return 0, 0, false, false
	}
	rgb := false
	for {
		// A marker: 0xff (any number of them), then its code.
		b, err := br.ReadByte()
		if err != nil || b != 0xff {
			return 0, 0, false, false
		}
		for b == 0xff {
			if b, err = br.ReadByte(); err != nil {
				return 0, 0, false, false
			}
		}
		var l [2]byte
		if _, err := io.ReadFull(br, l[:]); err != nil {
			return 0, 0, false, false
		}
		n := int(l[0])<<8 | int(l[1]) - 2
		if n < 0 {
			return 0, 0, false, false
		}
		switch {
		case b == 0xc0 || b == 0xc1 || b == 0xc2:
			var f [6]byte
			if n < 6 {
				return 0, 0, false, false
			}
			if _, err := io.ReadFull(br, f[:]); err != nil {
				return 0, 0, false, false
			}
			h, w = int(f[1])<<8|int(f[2]), int(f[3])<<8|int(f[4])
			comps := int(f[5])
			ok = f[0] == 8 && w > 0 && h > 0 && (comps == 1 || comps == 3 && !rgb)
			return w, h, comps == 1, ok
		case b >= 0xc3 && b <= 0xcf && b != 0xc4 && b != 0xc8 && b != 0xcc:
			return 0, 0, false, false // lossless, hierarchical or arithmetic
		case b == 0xee && n >= 12:
			// Adobe's segment: transform 0 on three components is RGB.
			var a [12]byte
			if _, err := io.ReadFull(br, a[:]); err != nil {
				return 0, 0, false, false
			}
			if string(a[:5]) == "Adobe" && a[11] == 0 {
				rgb = true
			}
			n -= 12
		}
		if _, err := br.Discard(n); err != nil {
			return 0, 0, false, false
		}
	}
}

// Close writes the tree of pages and the cross-reference table.
func (d *Document) Close() error {
	c := d.c
	if len(d.kids) == 0 {
		return errors.New("goimgtools: pdf: a document of no page")
	}
	d.obj(pages)
	c.printf("<< /Type /Pages /Kids [")
	for i, k := range d.kids {
		if i > 0 {
			c.printf(" ")
		}
		c.printf("%d 0 R", k)
	}
	c.printf("] /Count %d >>\nendobj\n", len(d.kids))
	// The cross-reference table: every object, in order.
	xref := c.n
	c.printf("xref\n0 %d\n0000000000 65535 f \n", len(d.offsets)+1)
	for _, off := range d.offsets {
		if off == 0 {
			c.printf("0000000000 65535 f \n")
			continue
		}
		c.printf("%010d 00000 n \n", off)
	}
	c.printf("trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(d.offsets)+1, catalog, xref)
	if c.err != nil {
		return c.err
	}
	return c.w.Flush()
}

type bufferWriter struct{ b []byte }

func (w *bufferWriter) Write(p []byte) (int, error) { w.b = append(w.b, p...); return len(p), nil }

// rowFilter filters rows as PNG's predictor 15 lets each choose: the
// filter whose output is least in sum of absolute values.
type rowFilter struct {
	bpp        int
	prev, out  []byte
	candidates [5][]byte
}

func newRowFilter(w, bpp int) *rowFilter {
	f := &rowFilter{bpp: bpp, prev: make([]byte, w*bpp), out: make([]byte, 1+w*bpp)}
	for i := range f.candidates {
		f.candidates[i] = make([]byte, w*bpp)
	}
	return f
}

// filter returns the row with its filter byte first; cur is kept as the
// previous row.
func (f *rowFilter) filter(cur []byte) []byte {
	bpp, prev := f.bpp, f.prev
	best, bestSum := 0, -1
	for t := 0; t < 5; t++ {
		d := f.candidates[t]
		sum := 0
		for i := range cur {
			var a, b, c int
			if i >= bpp {
				a = int(cur[i-bpp])
				c = int(prev[i-bpp])
			}
			b = int(prev[i])
			var p int
			switch t {
			case 1:
				p = a
			case 2:
				p = b
			case 3:
				p = (a + b) / 2
			case 4:
				pa, pb, pc := abs(b-c), abs(a-c), abs(a+b-2*c)
				switch {
				case pa <= pb && pa <= pc:
					p = a
				case pb <= pc:
					p = b
				default:
					p = c
				}
			}
			v := cur[i] - uint8(p)
			d[i] = v
			sum += abs(int(int8(v)))
		}
		if bestSum < 0 || sum < bestSum {
			best, bestSum = t, sum
		}
	}
	f.out[0] = byte(best)
	copy(f.out[1:], f.candidates[best])
	copy(f.prev, cur)
	return f.out
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// rowsOf converts strips into rows of 8-bit RGB (or grey) and, when wanted,
// alpha.
func rowsOf(src pipeline.Source, grey bool, fn func(colour, alpha []byte) error) error {
	b := src.Bounds()
	w := b.Dx()
	var s pipeline.Source = noClose{src}
	if !grey {
		s = pipeline.Map(noClose{src}, func(*image.NRGBA) error { return nil })
		defer s.Close()
	}
	ch := 3
	if grey {
		ch = 1
	}
	env := pipeline.EnvOf(src)
	need := int64(w) * int64(ch+1)
	if err := env.Budget.Reserve(need, "pdf row"); err != nil {
		return err
	}
	defer env.Budget.Release(need)
	row, arow := make([]byte, w*ch), make([]byte, w)
	y := b.Min.Y
	for {
		m, err := s.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		r := m.Bounds()
		for yy := r.Min.Y; yy < r.Max.Y; yy++ {
			switch p := m.(type) {
			case *image.NRGBA:
				px := p.Pix[p.PixOffset(r.Min.X, yy):]
				pixels.ToRGB(row, px[:4*w])
				for x := range arow {
					arow[x] = px[4*x+3]
				}
			case *image.Gray:
				copy(row, p.Pix[p.PixOffset(r.Min.X, yy):][:w])
			case *image.Gray16:
				px := p.Pix[p.PixOffset(r.Min.X, yy):]
				for x := 0; x < w; x++ {
					row[x] = px[2*x] // the high byte, as color.GrayModel takes it
				}
			default:
				for x := 0; x < w; x++ {
					row[x] = color.GrayModel.Convert(m.At(r.Min.X+x, yy)).(color.Gray).Y
				}
			}
			if err := fn(row, arow); err != nil {
				return err
			}
			y++
		}
	}
	if y != b.Max.Y {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func encodeFlate(c *counter, src pipeline.Source, grey bool, maskZ *gflate.Zlib, maskRows *rowFilter) error {
	ch := 3
	if grey {
		ch = 1
	}
	zw := gflate.NewZlib(c)
	rf := newRowFilter(src.Bounds().Dx(), ch)
	err := rowsOf(src, grey, func(colour, alpha []byte) error {
		if _, err := zw.Write(rf.filter(colour)); err != nil {
			return err
		}
		if maskZ != nil {
			if _, err := maskZ.Write(maskRows.filter(alpha)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

// alphaTap passes strips (its own, mapped) on to the JPEG encoder, their
// alpha kept aside.
type alphaTap struct {
	pipeline.Source
	maskZ    *gflate.Zlib
	maskRows *rowFilter
	arow     []byte
	err      error
}

func (a *alphaTap) Close() error { return nil }

func (a *alphaTap) Next() (image.Image, error) {
	m, err := a.Source.Next()
	if err != nil || a.maskZ == nil {
		return m, err
	}
	n := m.(*image.NRGBA)
	r := n.Rect
	for y := r.Min.Y; y < r.Max.Y; y++ {
		px := n.Pix[n.PixOffset(r.Min.X, y):]
		for x := range a.arow {
			// The mask takes the alpha; the colours go on unmultiplied by it.
			a.arow[x], px[4*x+3] = px[4*x+3], 255
		}
		if _, err := a.maskZ.Write(a.maskRows.filter(a.arow)); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func encodeJPEG(c *counter, src pipeline.Source, o *Options, grey bool, maskZ *gflate.Zlib, maskRows *rowFilter) error {
	var s pipeline.Source = noClose{src}
	if grey && src.ColorModel() == color.Gray16Model {
		// 8-bit grey strips, for a JPEG of one component.
		g := ops.Grayscale(opaqueNoClose{src})
		defer g.Close()
		s = g
	}
	if maskZ != nil {
		mapped := pipeline.Map(noClose{src}, func(*image.NRGBA) error { return nil })
		defer mapped.Close()
		s = &alphaTap{Source: mapped, maskZ: maskZ, maskRows: maskRows, arow: make([]byte, src.Bounds().Dx())}
	}
	return jpegstream.Encode(c, s, &jpegstream.Options{Quality: o.Quality, Subsampling: o.Subsampling})
}
