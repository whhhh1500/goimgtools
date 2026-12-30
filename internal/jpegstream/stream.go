// Copyright 2009 The Go Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the licenses/LICENSE-GO file.

package jpegstream

// The decoder is Go's image/jpeg decoder (go1.27.1): reader.go, huffman.go,
// scan.go and dct.go are the standard library's files. The changes are:
//
//   - processSOS is split into beginScan (the header) and scanRow (one MCU
//     row), so a scan can be decoded a row at a time;
//   - the image buffers (img1, img3, blackPix) are a band of a few MCU rows
//     instead of the whole image;
//   - a baseline image whose first scan holds every component is decoded
//     straight into that band, strip by strip;
//   - every other image (progressive, or sequential with the components in
//     separate scans) is decoded with its scans in step when the input can be
//     read at any offset (multiscan.go); otherwise it stores its DCT
//     coefficients in a pipeline.Scratch, which is a temporary file when it
//     does not fit in the memory budget, and turns them into pixels band by
//     band after the last scan;
//   - applyBlack works on a band;
//   - the entropy-coded data is read 64 bits at a time (fillBits), the
//     Huffman look-up tables have 11 bits, and a further table decodes a
//     coefficient's extra bits with its code; a baseline block is decoded by
//     decodeBlock, which dequantizes as it goes, and the inverse DCT skips
//     the arithmetic on rows of zeros;
//   - ShrinkOnLoad decodes the image reduced by 2, 4 or 8 (dct.go's reduced
//     IDCTs), which jpeg.Decode cannot;
//   - the pixels are libjpeg-turbo's (and so Pillow's and sharp's), not
//     jpeg.Decode's: the inverse DCT is libjpeg's accurate integer one
//     (islow.go), and a colour image comes out as RGBA, its chroma brought
//     back to full size and converted as libjpeg does (ycc.go); KeepYCbCr
//     keeps the YCbCr strips instead, as ShrinkOnLoad does.
//
// The arithmetic apart, the decoding is jpeg.Decode's, but for a corrupt
// progressive scan that ends inside an end-of-band run, whose rest
// jpeg.Decode carries into the next scan (libjpeg ends it with the scan, as
// the scans decoded in step must).

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// coefStore holds the DCT coefficients of every block of every component,
// 64 int16 per block, in a Scratch. Scans visit a component's block rows in
// increasing order, so each component keeps a window of v block rows that is
// read and written back as the scan moves down.
type coefStore struct {
	sc   *pipeline.Scratch
	comp [maxComponents]coefComp
}

type coefComp struct {
	off    int64 // offset of the component's region in the Scratch
	stride int   // blocks per block row
	rows   int   // block rows
	v      int   // block rows per window (the vertical sampling factor)
	win    []byte
	w0     int // first block row in win, or -1
	dirty  bool
}

const blockBytes = 2 * blockSize

// testMCURows, when positive, forces the band height (tests only).
var testMCURows int

func (c *coefStore) flush(ci int) error {
	p := &c.comp[ci]
	if !p.dirty {
		return nil
	}
	p.dirty = false
	n := min(p.v, p.rows-p.w0) * p.stride * blockBytes
	_, err := c.sc.WriteAt(p.win[:n], p.off+int64(p.w0)*int64(p.stride)*blockBytes)
	return err
}

func (c *coefStore) flushAll() error {
	for i := range c.comp {
		if c.comp[i].win == nil {
			continue
		}
		if err := c.flush(i); err != nil {
			return err
		}
	}
	return nil
}

// at returns the 128 bytes of block (bx, by) of component ci, loading the
// window that holds it.
func (c *coefStore) at(ci, bx, by int) ([]byte, error) {
	p := &c.comp[ci]
	if p.win == nil || bx < 0 || bx >= p.stride || by < 0 || by >= p.rows {
		return nil, FormatError("block outside the image")
	}
	if r0 := by / p.v * p.v; r0 != p.w0 {
		if err := c.flush(ci); err != nil {
			return nil, err
		}
		n := min(p.v, p.rows-r0) * p.stride * blockBytes
		if _, err := c.sc.ReadAt(p.win[:n], p.off+int64(r0)*int64(p.stride)*blockBytes); err != nil {
			return nil, err
		}
		p.w0 = r0
	}
	o := ((by-p.w0)*p.stride + bx) * blockBytes
	return p.win[o : o+blockBytes : o+blockBytes], nil
}

// load reads the coefficients zigStart to zigEnd (in zig-zag order) of a
// block; a scan reads and changes no others. A narrow range (the DC scans,
// the first luma AC scan of the usual progression) converts only its own
// coefficients.
func (c *coefStore) load(ci, bx, by int, b *block, zigStart, zigEnd int32) error {
	w, err := c.at(ci, bx, by)
	if err != nil {
		return err
	}
	if zigEnd-zigStart < blockSize/2 {
		for zig := zigStart; zig <= zigEnd; zig++ {
			u := unzig[zig]
			b[u] = int32(int16(binary.LittleEndian.Uint16(w[2*u:])))
		}
		return nil
	}
	for i := range b {
		b[i] = int32(int16(binary.LittleEndian.Uint16(w[2*i:])))
	}
	return nil
}

// save writes back the range load read.
func (c *coefStore) save(ci, bx, by int, b *block, zigStart, zigEnd int32) error {
	w, err := c.at(ci, bx, by)
	if err != nil {
		return err
	}
	c.comp[ci].dirty = true
	if zigEnd-zigStart < blockSize/2 {
		for zig := zigStart; zig <= zigEnd; zig++ {
			u := unzig[zig]
			v := b[u]
			if v != int32(int16(v)) {
				return FormatError("DCT coefficient out of range")
			}
			binary.LittleEndian.PutUint16(w[2*u:], uint16(int16(v)))
		}
		return nil
	}
	for i, v := range b {
		if v != int32(int16(v)) {
			// Only corrupt data produces coefficients this large.
			return FormatError("DCT coefficient out of range")
		}
		binary.LittleEndian.PutUint16(w[2*i:], uint16(int16(v)))
	}
	return nil
}

type stream struct {
	d    *decoder
	env  *pipeline.Env
	k    int         // MCU rows per band
	my   int         // next MCU row to output
	rgba *image.RGBA // band for applyBlack and up
	raw  bool        // KeepYCbCr: hand out YCbCr strips
	even bool        // bands of a multiple of 16 rows (planBand)
	// ConvertRows: only the bands of these rows are converted to RGBA, the
	// others handed out as YCbCr; pending is such a band, to follow the row
	// of the band before that waited for its chroma.
	rgbRows [][2]int
	pending image.Image
	// filled is how many rows of the next RGBA strip are in rgba already:
	// with ConvertRows the strips begin and end at multiples of 16 rows,
	// and one waits for the band after when its last row does.
	filled int
	up     *upsampler // the conversion of YCbCr to RGB
	// The band decoded and being converted, a few rows at a time: its
	// first row, its rows, the rows of the image it gives, the next of
	// them to convert.
	bandY0, bandY1        int
	convFrom, convTo, pos int
	converting            bool
	reserved              int64
	band                  int64 // the part of reserved that is the band (planBand)
	started               bool  // Next has been called
	scanned               bool  // full mode: every scan has been read (or planned)
	// ra, if set, gives random access to the input (WithRandomAccess);
	// cursors are the scans of a full-mode image (multiscan.go).
	ra      func() (io.ReaderAt, int64, error)
	cursors []*cursor
	rest    *cursor // Open's reader, at the scan where planScans stopped
	held    int64   // what the cursors and their tables take
	done    bool
	err     error
}

// Open reads the JPEG headers up to the first scan and returns a Source that
// decodes the pixels on demand. env may be nil.
func Open(r io.Reader, env *pipeline.Env) (pipeline.Source, error) {
	if env == nil {
		env = pipeline.NewEnv(0, "")
	}
	d := newDecoder(r)
	// Check for the Start Of Image marker.
	if err := d.readFull(d.tmp[:2]); err != nil {
		return nil, err
	}
	if d.tmp[0] != 0xff || d.tmp[1] != soiMarker {
		return nil, FormatError("missing SOI marker")
	}
	for {
		sos, eoi, err := d.nextSegment()
		if err != nil {
			return nil, err
		}
		if eoi {
			return nil, FormatError("missing SOS marker")
		}
		if sos {
			break
		}
	}
	d.finishMeta()
	// The errors the standard library reports after decoding.
	if d.nComp == 4 && !d.adobeTransformValid {
		return nil, UnsupportedError("unknown color model: 4-component JPEG doesn't have Adobe APP14 metadata")
	}
	if d.nComp == 3 && d.isRGB() {
		h0, h1, h2 := d.comp[0].h, d.comp[1].h, d.comp[2].h
		v0, v1, v2 := d.comp[0].v, d.comp[1].v, d.comp[2].v
		if (h1 != h2) || (h0%h1 != 0) || (v1 != v2) || (v0%v1 != 0) {
			return nil, errUnsupportedSubsamplingRatio
		}
	}
	d.full = d.progressive || d.scan.nComp != d.nComp

	s := &stream{d: d, env: env}
	if err := s.planBand(); err != nil {
		return nil, err
	}
	return s, nil
}

// planBand sizes the band for d.scale and reserves its memory; allocBand
// makes it when the first strip is decoded.
func (s *stream) planBand() error {
	d := s.d
	// Bytes per pixel row across the band buffers, at MCU-padded width.
	pw := 8 * d.maxH * d.mxx >> d.scale
	w, h := s.size()
	rowBytes := int64(pw)
	if d.nComp > 1 {
		rowBytes = 3 * int64(pw) // an upper bound for every subsampling
	}
	if d.nComp == 4 {
		rowBytes += int64(pw)
	}
	if d.nComp == 4 || s.converts() {
		rowBytes += 4 * int64(w)
	}
	mcuRows := 8 * d.maxV >> d.scale
	s.k = max(1, pipeline.StripRows(rowBytes, h)/mcuRows)
	if testMCURows > 0 {
		s.k = testMCURows
	} else if s.even && mcuRows*s.k%16 != 0 {
		// YCbCr handed out to the encoder, which works in bands of 16
		// rows: bands of 8 it would copy into one of its own.
		s.k++
	}
	bandBytes := func() int64 {
		need := rowBytes * int64(mcuRows*s.k)
		if s.converts() {
			// The strips handed out a few rows at a time instead of the
			// band's RGBA, and the row held back.
			need += 4*int64(w)*int64(s.chunkRows()) + 3*int64(w) + 8 - 4*int64(w)*int64(mcuRows*s.k)
		}
		return need
	}
	need := bandBytes()
	s.env.Budget.Release(s.band)
	s.reserved -= s.band
	s.band = 0
	if err := s.env.Budget.Reserve(need, "jpeg band"); err != nil {
		// A band of one MCU row is all the decoder needs.
		if s.k == 1 || testMCURows > 0 {
			return err
		}
		s.k = 1
		need = bandBytes()
		if err := s.env.Budget.Reserve(need, "jpeg band"); err != nil {
			return err
		}
	}
	s.reserved += need
	s.band = need
	return nil
}

// allocBand makes the band planBand sized.
func (s *stream) allocBand() {
	d := s.d
	pw := 8 * d.maxH * d.mxx >> d.scale
	mcuRows := 8 * d.maxV >> d.scale
	band := image.Rect(0, 0, pw, mcuRows*s.k)
	if d.nComp == 1 {
		d.img1 = image.NewGray(band)
	} else {
		d.img3 = image.NewYCbCr(band, d.bandRatio())
	}
	if d.nComp == 4 {
		d.blackStride = 8 * d.comp[3].h * d.mxx
		d.blackPix = make([]byte, d.blackStride*8*d.comp[3].v*s.k)
	}
	if d.nComp == 4 {
		s.rgba = image.NewRGBA(image.Rect(0, 0, d.width, mcuRows*s.k))
	}
	if s.converts() {
		w, h := s.size()
		s.rgba = image.NewRGBA(image.Rect(0, 0, w, s.chunkRows()))
		// libjpeg interpolates chroma unless it decodes blocks to a pixel.
		s.up = newUpsampler(d.bandRatio(), w, h, d.isRGB(), d.scale < 3, s.env)
	}
}

// chunkRows is how many RGBA rows a strip has at most: 8, or with helpers,
// who share out the converting, a whole band and the row held back. With
// ConvertRows, 16, the encoder's bands, or a unit of those.
func (s *stream) chunkRows() int {
	switch helpers := s.env.Helpers() > 0; {
	case s.rgbRows != nil && helpers:
		return s.unitRows()
	case s.rgbRows != nil:
		return 16
	case helpers:
		return (8*s.d.maxV>>s.d.scale)*s.k + 1
	}
	return 8
}

// unitRows is the fewest rows that are whole bands and a multiple of 16.
func (s *stream) unitRows() int {
	bandRows := (8 * s.d.maxV >> s.d.scale) * s.k
	unit := bandRows
	for unit%16 != 0 {
		unit += bandRows
	}
	return unit
}

// converts reports whether the strips of a three-component image are
// turned into RGBA: always for one stored as red, green and blue, unless
// KeepYCbCr for YCbCr.
func (s *stream) converts() bool {
	return s.d.nComp == 3 && (s.d.isRGB() || !s.raw)
}

// KeepYCbCr makes the decoder hand out the YCbCr strips of a colour image
// as they are, its chroma as stored, for a consumer that takes them so (an
// encoder that would otherwise convert them back): the decoded pixels are
// libjpeg's, but not converted to RGB. It must be called before the first
// Next.
func (s *stream) KeepYCbCr() {
	if s.started || s.raw {
		return
	}
	s.raw, s.even = true, true
	s.planBand() // a smaller band than the one reserved
}

// ConvertRows asks for the rows y0 to y1 of the image in RGB and lets the
// others be handed out as YCbCr, as KeepYCbCr does, for a consumer that
// changes those rows only (an overlay) on the way to an encoder that takes
// YCbCr: the bands the rows are in are converted as ever, the rest not.
// Each call adds rows. The rows are widened to whole units of the band's
// height and 16 rows (the encoder's), so that no such unit is part RGBA
// and part YCbCr. The RGBA strips begin at a multiple of 16 rows and end at
// one or with the image, and are the consumer's to draw on until the next
// Next. It must be called before the first Next; false when the image is
// not converted from YCbCr (gray, RGB, CMYK) or shrunk on load, decoding
// has started, or the memory limit does not allow the strips.
func (s *stream) ConvertRows(y0, y1 int) bool {
	if s.started || !s.converts() || s.d.isRGB() || s.d.scale != 0 {
		return false
	}
	if s.rgbRows == nil {
		s.rgbRows, s.even = [][2]int{}, true
		if s.planBand() != nil {
			s.rgbRows, s.even = nil, false
			s.planBand()
			return false
		}
	}
	if y0 < y1 {
		s.rgbRows = append(s.rgbRows, [2]int{y0, y1})
	}
	return true
}

// wantsRGB reports whether the band of rows r is to be converted (see
// ConvertRows).
func (s *stream) wantsRGB(r image.Rectangle) bool {
	unit := s.unitRows()
	for _, rr := range s.rgbRows {
		lo, hi := rr[0]/unit*unit, (rr[1]+unit-1)/unit*unit
		if lo < r.Max.Y && r.Min.Y < hi {
			return true
		}
	}
	return false
}

// rawBand hands out the band of rows r as YCbCr. When the band before was
// converted, its last row is still held for this band's chroma: the strip
// that waits for that row comes first, and the band after it.
func (s *stream) rawBand(r image.Rectangle) image.Image {
	d := s.d
	_, h := s.size()
	band := s.finishBand(r)
	if s.up.held {
		s.up.held = false
		s.up.convert(d.img3, r.Min.Y, r.Min.Y-1, r.Min.Y, s.rgbaFrom(s.filled))
		s.filled++
	}
	// A converted band after this one needs its last chroma row.
	s.up.holdChroma(d.img3, r.Min.Y, r.Max.Y, r.Max.Y == h)
	if n := s.filled; n > 0 {
		s.filled, s.pending = 0, band
		return &image.RGBA{Pix: s.rgba.Pix[:n*s.rgba.Stride], Stride: s.rgba.Stride, Rect: image.Rect(0, r.Min.Y-n, r.Dx(), r.Min.Y)}
	}
	return band
}

// rgbaFrom is the rows of rgba from row y on.
func (s *stream) rgbaFrom(y int) *image.RGBA {
	return &image.RGBA{Pix: s.rgba.Pix[y*s.rgba.Stride:], Stride: s.rgba.Stride, Rect: image.Rect(0, y, s.rgba.Rect.Dx(), s.rgba.Rect.Dy())}
}

// size is the size of the image as decoded.
func (s *stream) size() (w, h int) {
	k := 1<<s.d.scale - 1
	return (s.d.width + k) >> s.d.scale, (s.d.height + k) >> s.d.scale
}

// ShrinkOnLoad makes the decoder produce the image reduced by k (2, 4 or 8):
// each 8×8 block of every component becomes 4×4, 2×2 or 1×1 pixels by
// libjpeg's reduced inverse DCTs (idctred.go), the chroma keeping its
// subsampling. The image is ceil(w/k) × ceil(h/k). It must be called before
// the first Next, and reports false, leaving the image as it is, for CMYK
// and RGB images and for subsampling other than 4:4:4, 4:2:2, 4:2:0 and
// 4:4:0.
func (s *stream) ShrinkOnLoad(k int) bool { return s.shrinkOnLoad(k, false) }

// ShrinkOnLoadLibjpeg is ShrinkOnLoad as libjpeg-turbo's scaled decoding
// does it, to the byte: the chroma of a 4:2:0 image at twice the luma's
// reduction, so that it needs no upsampling (the strips' chroma is 4:4:4),
// the chroma of 4:2:2 and 4:4:0 brought up as libjpeg does (interpolated,
// but at 1/8).
func (s *stream) ShrinkOnLoadLibjpeg(k int) bool { return s.shrinkOnLoad(k, true) }

func (s *stream) shrinkOnLoad(k int, libjpeg bool) bool {
	d := s.d
	if s.started || d.flex || d.nComp == 4 || (d.nComp == 3 && d.isRGB()) {
		return false
	}
	if d.nComp == 3 {
		switch d.ratio {
		case image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422,
			image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440:
		default:
			return false
		}
	}
	switch k {
	case 2:
		d.setScale(1, libjpeg)
	case 4:
		d.setScale(2, libjpeg)
	case 8:
		d.setScale(3, libjpeg)
	default:
		return false
	}
	if err := s.planBand(); err != nil {
		// A smaller band than the one reserved always fits; this is
		// only for safety.
		d.setScale(0, false)
		s.planBand()
		return false
	}
	return true
}

// setScale has the image decoded reduced by 2^scale: every component's
// blocks alike, or (libjpeg) at the size libjpeg-turbo's
// jpeg_calc_output_dimensions gives them, twice the size while the
// component's blocks, at twice, still fit the image's (a chroma half the
// size across and down takes blocks twice as large, and comes out at the
// size of the luma).
func (d *decoder) setScale(scale uint, libjpeg bool) {
	d.scale = scale
	least := 8 >> scale
	for i := 0; i < d.nComp; i++ {
		c, size, sc := d.comp[i], least, scale
		for libjpeg && size < 8 && (d.maxH*least)%(c.h*size*2) == 0 && (d.maxV*least)%(c.v*size*2) == 0 {
			size, sc = size*2, sc-1
		}
		d.cscale[i] = sc
	}
}

// bandRatio is the subsampling of the band's chroma as decoded: the
// image's, but for 4:2:0 shrunk, whose chroma comes out at full size.
func (d *decoder) bandRatio() image.YCbCrSubsampleRatio {
	if d.nComp == 3 && d.scale > 0 && d.cscale[1] < d.scale {
		return image.YCbCrSubsampleRatio444
	}
	return d.ratio
}

// nextSegment is one iteration of the marker loop in the standard library's
// decode. It reports whether the segment was a scan header (now parsed by
// beginScan) or the End Of Image marker.
func (d *decoder) nextSegment() (sos, eoi bool, err error) {
	for {
		err := d.readFull(d.tmp[:2])
		if err != nil {
			return false, false, err
		}
		for d.tmp[0] != 0xff {
			// Extraneous data is silently ignored, as libjpeg does; see the
			// standard library for the reasoning.
			d.tmp[0] = d.tmp[1]
			d.tmp[1], err = d.readByte()
			if err != nil {
				return false, false, err
			}
		}
		marker := d.tmp[1]
		if marker == 0 {
			// Treat "\xff\x00" as extraneous data.
			continue
		}
		for marker == 0xff {
			// Section B.1.1.2 says, "Any marker may optionally be preceded by any
			// number of fill bytes, which are bytes assigned code X'FF'".
			marker, err = d.readByte()
			if err != nil {
				return false, false, err
			}
		}
		if marker == eoiMarker { // End Of Image.
			return false, true, nil
		}
		if rst0Marker <= marker && marker <= rst7Marker {
			// A restart marker after the final entropy coded segment is
			// ignored as a harmless error.
			continue
		}

		// Read the 16-bit length of the segment. The value includes the 2 bytes for the
		// length itself, so we subtract 2 to get the number of remaining bytes.
		if err = d.readFull(d.tmp[:2]); err != nil {
			return false, false, err
		}
		n := int(d.tmp[0])<<8 + int(d.tmp[1]) - 2
		if n < 0 {
			return false, false, FormatError("short segment length")
		}

		switch marker {
		case sof0Marker, sof1Marker, sof2Marker:
			d.baseline = marker == sof0Marker
			d.progressive = marker == sof2Marker
			err = d.processSOF(n)
		case dhtMarker:
			err = d.processDHT(n)
		case dqtMarker:
			err = d.processDQT(n)
		case sosMarker:
			return true, false, d.beginScan(n)
		case driMarker:
			err = d.processDRI(n)
		case app0Marker:
			err = d.processApp0Marker(n)
		case app1Marker:
			err = d.processApp1(n)
		case app2Marker:
			err = d.processApp2(n)
		case app13Marker:
			err = d.processApp13(n)
		case app14Marker:
			err = d.processApp14Marker(n)
		default:
			if app0Marker <= marker && marker <= app15Marker || marker == comMarker {
				err = d.ignore(n)
			} else if marker < 0xc0 { // See Table B.1 "Marker code assignments".
				err = FormatError("unknown marker")
			} else {
				err = UnsupportedError("unknown marker")
			}
		}
		return false, false, err
	}
}

func (s *stream) Env() *pipeline.Env { return s.env }
func (s *stream) Bounds() image.Rectangle {
	w, h := s.size()
	return image.Rect(0, 0, w, h)
}
func (s *stream) Opaque() bool { return true }

// Meta returns the EXIF block and ICC profile found before the first scan.
func (s *stream) Meta() pipeline.Meta { return s.d.meta }

// Subsampling reports the chroma subsampling of the image as decoded,
// that of the strips when they are Gray (gray true) or YCbCr (with
// KeepYCbCr): the image's, but 4:4:4 for a 4:2:0 image shrunk on load; ok is
// false for CMYK and RGB images.
func (s *stream) Subsampling() (ratio image.YCbCrSubsampleRatio, gray, ok bool) {
	d := s.d
	switch {
	case d.nComp == 1:
		return 0, true, true
	case d.nComp == 3 && !d.isRGB():
		return d.bandRatio(), false, true
	}
	return 0, false, false
}

// Buffered reports whether the image needs its coefficients stored
// (progressive, or sequential with the components in separate scans).
func (s *stream) Buffered() bool { return s.d.full }

// StoredColorModel is how the file stores its pixels, which the strips
// are converted from: gray, YCbCr, RGB or CMYK.
func (s *stream) StoredColorModel() color.Model {
	d := s.d
	switch {
	case d.nComp == 1:
		return color.GrayModel
	case d.nComp == 4:
		return color.CMYKModel
	case d.isRGB():
		return color.RGBAModel
	}
	return color.YCbCrModel
}

func (s *stream) ColorModel() color.Model {
	d := s.d
	switch {
	case d.nComp == 1:
		return color.GrayModel
	case d.nComp == 4:
		return color.CMYKModel
	case d.isRGB() || s.converts():
		return color.RGBAModel
	}
	return color.YCbCrModel
}

func (s *stream) Close() error {
	var err error
	if s.d.coef != nil && s.d.coef.sc != nil {
		err = s.d.coef.sc.Close()
		s.d.coef.sc = nil
	}
	if s.reserved != 0 {
		s.env.Budget.Release(s.reserved)
		s.reserved = 0
	}
	if s.err == nil {
		s.err = errors.New("goimgtools: jpeg: closed")
	}
	return err
}

// scanAll reads every scan of a progressive or multi-scan image into the
// coefficient store, through to the End Of Image marker. Given cursors
// (multiscan.go), it reads their scans first, one after the other, and then
// goes on from s.rest if it is set.
func (s *stream) scanAll(cursors []*cursor) error {
	d := s.d
	c := &coefStore{}
	var total, win int64
	for i := 0; i < d.nComp; i++ {
		p := &c.comp[i]
		p.off, p.stride, p.rows, p.v, p.w0 = total, d.mxx*d.comp[i].h, d.myy*d.comp[i].v, d.comp[i].v, -1
		total += int64(p.stride) * int64(p.rows) * blockBytes
		win += int64(p.stride) * int64(p.v) * blockBytes
	}
	if err := s.env.Budget.Reserve(win, "jpeg coefficient windows"); err != nil {
		return err
	}
	s.reserved += win
	for i := 0; i < d.nComp; i++ {
		p := &c.comp[i]
		p.win = make([]byte, p.stride*p.v*blockBytes)
	}
	sc, err := pipeline.NewScratch(s.env, total)
	if err != nil {
		return err
	}
	c.sc = sc
	d.coef = c
	for i, cur := range cursors {
		// Let go of the scan, its buffer and its tables, once read.
		cursors[i] = nil
		if d.unused(&cur.scan) {
			continue
		}
		d.enter(cur)
		for my := 0; my < d.myy; my++ {
			if err := d.scanRow(my); err != nil {
				return err
			}
		}
		d.leave(cur)
		d.overrun = d.overrun || d.eobRun != 0
		if err := c.flushAll(); err != nil {
			return err
		}
	}
	if cursors != nil {
		if s.rest == nil {
			return nil
		}
		d.enter(s.rest)
	}
	for {
		if d.unused(&d.scan) {
			if err := d.skipEntropy(); err != nil {
				return err
			}
		}
		for my := 0; my < d.myy && !d.unused(&d.scan); my++ {
			if err := d.scanRow(my); err != nil {
				return err
			}
		}
		d.overrun = d.overrun || d.eobRun != 0
		if err := c.flushAll(); err != nil {
			return err
		}
		for {
			sos, eoi, err := d.nextSegment()
			if err != nil {
				return err
			}
			if eoi {
				return nil
			}
			if sos {
				break
			}
		}
	}
}

// reconstructBand is the standard library's reconstructProgressiveImage for
// MCU rows [my0, my1), writing into the band.
func (s *stream) reconstructBand(my0, my1 int) error {
	d := s.d
	if d.img1 != nil {
		clear(d.img1.Pix)
	} else {
		clear(d.img3.Y)
		clear(d.img3.Cb)
		clear(d.img3.Cr)
		clear(d.blackPix)
	}
	var b block
	for i := 0; i < d.nComp; i++ {
		if !d.touched[i] {
			continue
		}
		v := 8 * d.maxV / d.comp[i].v
		h := 8 * d.maxH / d.comp[i].h
		vi := d.comp[i].v
		for by := my0 * vi; by < my1*vi && by*v < d.height; by++ {
			for bx := 0; bx*h < d.width; bx++ {
				if err := d.coef.load(i, bx, by, &b, 0, blockSize-1); err != nil {
					return err
				}
				d.dequantize(&b, i)
				if err := d.reconstructBlock(&b, bx, by-my0*vi, i, false); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *stream) Next() (image.Image, error) {
	if s.pending != nil {
		m := s.pending
		s.pending = nil
		return m, nil
	}
	if s.converting {
		if m := s.nextChunk(); m != nil {
			return m, nil
		}
	}
	if s.done {
		return nil, io.EOF
	}
	if s.err != nil {
		return nil, s.err
	}
	strip, err := s.next()
	if err != nil {
		if err != io.EOF {
			s.err = err
		}
		return nil, err
	}
	return strip, nil
}

func (s *stream) next() (image.Image, error) {
	d := s.d
	if !s.started {
		s.started = true
		s.allocBand()
	}
	if d.full && !s.scanned {
		if err := s.startScans(); err != nil {
			return nil, err
		}
		s.scanned = true
	}
	if s.my >= d.myy { // an image with no rows
		if !d.full {
			if err := s.finishStream(); err != nil {
				return nil, err
			}
		}
		s.done = true
		return nil, io.EOF
	}
	my0, my1 := s.my, min(s.my+s.k, d.myy)
	d.bandMy = my0
	if d.rowCoef[0] != nil {
		if err := s.stepRows(my0, my1); err != nil {
			return nil, err
		}
	} else if d.full {
		if err := s.reconstructBand(my0, my1); err != nil {
			return nil, err
		}
	} else {
		s.startIDCT()
		for my := my0; my < my1; my++ {
			if err := d.scanRow(my); err != nil {
				d.idctDone()
				return nil, err
			}
		}
		// The band's pixels, before they are converted.
		if err := d.idctDone(); err != nil {
			return nil, err
		}
	}
	s.my = my1
	if my1 == d.myy {
		if !d.full {
			if err := s.finishStream(); err != nil {
				return nil, err
			}
		}
		s.done = true
	}
	mcuRows := 8 * d.maxV >> d.scale
	w, h := s.size()
	r := image.Rect(0, my0*mcuRows, w, min(my1*mcuRows, h))
	if s.up != nil && s.rgbRows != nil && !s.wantsRGB(r) {
		return s.rawBand(r), nil
	}
	if s.up != nil {
		// Converted and handed out a few rows at a time.
		last := r.Max.Y == h
		s.bandY0, s.bandY1 = r.Min.Y, r.Max.Y
		s.convFrom, s.convTo = s.up.span(r.Min.Y, r.Max.Y, last)
		s.pos, s.converting = s.convFrom, true
		if s.convFrom == s.convTo {
			s.up.hold(d.img3, s.bandY0, s.bandY1, false)
			s.converting = false
			if s.done {
				return nil, io.EOF
			}
			return s.next()
		}
		if m := s.nextChunk(); m != nil {
			return m, nil
		}
		return s.next()
	}
	return s.finishBand(r), nil
}

// nextChunk converts the next rows of the band into an RGBA strip; after
// the last, it keeps what the next band needs. It returns nil when the strip
// waits for rows of that band (see filled).
func (s *stream) nextChunk() image.Image {
	from := s.pos - s.filled // the strip's first row
	to := min(from+s.rgba.Rect.Dy(), s.convTo)
	s.up.convert(s.d.img3, s.bandY0, s.pos, to, s.rgbaFrom(s.filled))
	r := image.Rect(0, from, s.rgba.Rect.Dx(), to)
	s.pos, s.filled = to, 0
	_, h := s.size()
	if s.pos == s.convTo {
		s.up.hold(s.d.img3, s.bandY0, s.bandY1, s.bandY1 == h)
		s.converting = false
	}
	if s.rgbRows != nil && r.Dy() < s.rgba.Rect.Dy() && to < h {
		s.filled = r.Dy()
		return nil
	}
	return &image.RGBA{Pix: s.rgba.Pix[:r.Dy()*s.rgba.Stride], Stride: s.rgba.Stride, Rect: r}
}

// finishStream reads what follows the single scan of a streamed image, up
// to the End Of Image marker. The standard library would decode a further
// scan over the pixels already produced; those pixels have left, so such a
// file is rejected.
func (s *stream) finishStream() error {
	for {
		sos, eoi, err := s.d.nextSegment()
		if err != nil {
			return err
		}
		if eoi {
			return nil
		}
		if sos {
			return UnsupportedError("another scan after a complete sequential scan")
		}
	}
}

// finishBand turns the band into the strip for rows r, applying the
// standard library's applyBlack, or up's conversion to RGB, where they
// apply.
func (s *stream) finishBand(r image.Rectangle) image.Image {
	d := s.d
	if d.img1 != nil {
		m := *d.img1
		m.Rect = r
		return &m
	}
	m := *d.img3
	m.Rect = r
	img3 := &m
	if d.nComp == 4 {
		return s.applyBlack(img3)
	}
	return img3
}

// applyBlack is the standard library's applyBlack for one band.
func (s *stream) applyBlack(img3 *image.YCbCr) image.Image {
	d := s.d
	bounds := img3.Bounds()
	out := &image.CMYK{Pix: s.rgba.Pix[:bounds.Dy()*s.rgba.Stride], Stride: s.rgba.Stride, Rect: bounds}
	if d.adobeTransform != adobeTransformUnknown {
		// YCbCrK: convert the YCbCr part to RGB (CMY after the implicit
		// inversion) and patch in the inverted K. imageutil.DrawYCbCr, which
		// the standard library calls here, only handles these four ratios
		// and otherwise leaves the pixels zero.
		clear(out.Pix)
		switch img3.SubsampleRatio {
		case image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422,
			image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440:
			img := &image.RGBA{Pix: out.Pix, Stride: out.Stride, Rect: bounds}
			draw.Draw(img, bounds, img3, bounds.Min, draw.Src)
		}
		for iBase, y := 0, bounds.Min.Y; y < bounds.Max.Y; iBase, y = iBase+out.Stride, y+1 {
			for i, x := iBase+3, bounds.Min.X; x < bounds.Max.X; i, x = i+4, x+1 {
				out.Pix[i] = 255 - d.blackPix[(y-bounds.Min.Y)*d.blackStride+(x-bounds.Min.X)]
			}
		}
		return out
	}
	translations := [4]struct {
		src    []byte
		stride int
	}{
		{img3.Y, img3.YStride},
		{img3.Cb, img3.CStride},
		{img3.Cr, img3.CStride},
		{d.blackPix, d.blackStride},
	}
	if c := &d.comp; c[1].h == c[0].h && c[1].v == c[0].v && c[2].h == c[0].h && c[2].v == c[0].v && c[3].h == c[0].h && c[3].v == c[0].v {
		w := bounds.Dx()
		for y := range bounds.Dy() {
			var p [4][]byte
			for t := range p {
				p[t] = translations[t].src[y*translations[t].stride:][:w]
			}
			c, m, ye, k, o := p[0], p[1][:len(p[0])], p[2][:len(p[0])], p[3][:len(p[0])], out.Pix[y*out.Stride:][:4*w]
			for x := range c {
				if len(o) < 4 {
					break
				}
				binary.LittleEndian.PutUint32(o, ^(uint32(c[x]) | uint32(m[x])<<8 | uint32(ye[x])<<16 | uint32(k[x])<<24))
				o = o[4:]
			}
		}
		return out
	}
	for t, translation := range translations {
		subsample := d.comp[t].h != d.comp[0].h || d.comp[t].v != d.comp[0].v
		for iBase, y := 0, bounds.Min.Y; y < bounds.Max.Y; iBase, y = iBase+out.Stride, y+1 {
			sy := y - bounds.Min.Y
			if subsample {
				sy /= 2
			}
			for i, x := iBase+t, bounds.Min.X; x < bounds.Max.X; i, x = i+4, x+1 {
				sx := x - bounds.Min.X
				if subsample {
					sx /= 2
				}
				out.Pix[i] = 255 - translation.src[sy*translation.stride+sx]
			}
		}
	}
	return out
}
