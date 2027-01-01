package goimgtools

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"runtime/debug"

	"github.com/whhhh1500/goimgtools/internal/iccprof"
	"github.com/whhhh1500/goimgtools/internal/ops"
	"github.com/whhhh1500/goimgtools/internal/pngstream"
	"github.com/whhhh1500/goimgtools/internal/resize"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// A run: opening the input, assembling the pipeline for a recipe, and
// what can be asked about an image without writing it.

// Info is what Metadata reports: what the input file is. None of it is
// changed by the operations of a recipe.
type Info struct {
	// Format is the name of the format: "jpeg", "png", "webp", "gif",
	// "bmp", "tiff", "ico" or one added with RegisterFormat (see
	// Formats). For an
	// input that is not a file it says where the pixels come from: "text"
	// (Text), "blank" (Blank), "noise" (Noise), "join" (Join), "image"
	// (FromImage) or "source" (FromSource).
	Format string
	// Width and Height are the size of the image as it is stored.
	Width, Height int
	// HasAlpha reports whether the image can have transparent pixels.
	HasAlpha bool
	// Color is how the pixels are stored: "gray", "palette" (up to 256
	// colours from a table), "rgb", "ycbcr" (brightness and two colour
	// differences, as in JPEG and lossy WebP) or "cmyk". Transparency is
	// told by HasAlpha, not here.
	Color string
	// Bits is the number of bits of one channel of a pixel: 8 or 16.
	Bits int
	// Orientation is the EXIF orientation, 1 (upright) to 8; 1 when the
	// file does not say. Rotate() without arguments undoes it. From 5 on,
	// the upright image has Width and Height exchanged.
	Orientation int
	HasICC      bool // an ICC colour profile is embedded
	HasExif     bool
	// HasXmp reports whether the file carries an XMP packet (KeepXmp).
	HasXmp bool
	// HasIptc reports whether the file carries an IPTC record (KeepIptc).
	HasIptc bool
	// Density is the resolution the file records, in pixels per inch
	// (dots per inch); 0 when it records none.
	Density float64
}

// build opens the input and assembles the pipeline. env is nil for a
// top-level image, or the parent's for an overlay. With sizeOnly only the
// size of the result is wanted.
func (m *Image) build(env *pipeline.Env, sizeOnly bool) (pipeline.Source, io.Closer, string, pipeline.Meta, error) {
	if m.err != nil {
		return nil, nil, "", pipeline.Meta{}, m.err
	}
	f, format, err := m.openInput()
	if err != nil {
		return nil, nil, "", pipeline.Meta{}, err
	}
	return m.buildFrom(env, env == nil, f, format, sizeOnly, "")
}

// openInput opens the input and recognises its format.
func (m *Image) openInput() (*input, string, error) {
	if m.open == nil {
		return nil, "", errors.New("goimgtools: an Image is made with Open, FromBytes, FromReader, FromImage, FromSource or Text")
	}
	f, err := m.open()
	if err != nil {
		return nil, "", err
	}
	if f.gen != nil {
		return f, generated, nil
	}
	head, err := f.br.Peek(sniffLen)
	// A read that failed is remembered by the input; one that never
	// delivers anything is found here.
	if err != nil && err != io.EOF && err != bufio.ErrBufferFull && f.ioErr == nil {
		f.ioErr = err
	}
	def, err := sniff(head)
	if err != nil {
		f.Close()
		return nil, "", f.classify(err)
	}
	return f, def.Name, nil
}

func (m *Image) newEnv() *pipeline.Env {
	limit := m.limit
	if limit == 0 {
		limit = DefaultMemoryLimit
	}
	env := pipeline.NewEnv(limit, m.tempDir)
	env.SetContext(m.ctx)
	if n := m.threadCount(); n >= 4 {
		// The decoder and the operations work on the helpers too, so that
		// their cores do the encoder's work while they wait.
		env.ShareHelpers(n - 1)
	}
	return env
}

// decode starts the decoder on an opened input and holds the image against
// the limits. From then on what the decoder reports is sorted into bad
// input (ErrFormat) and everything else. It closes the input when it fails.
func (m *Image) decode(env *pipeline.Env, f *input, format string) (pipeline.Source, error) {
	src, err := f.decoder(format, env)
	if err != nil {
		f.Close()
		return nil, f.classify(err)
	}
	if format != generated {
		src = &decoded{Source: src, in: f}
	}
	if b := src.Bounds(); b.Empty() {
		err = fmt.Errorf("%w: the image has no pixels", ErrFormat)
	} else if limit := m.pixelLimit(); int64(b.Dx())*int64(b.Dy()) > limit {
		err = fmt.Errorf("%w: %dx%d is more than the limit of %d pixels (see LimitInputPixels)", ErrPixelLimit, b.Dx(), b.Dy(), limit)
	}
	if err != nil {
		src.Close()
		f.Close()
		return nil, err
	}
	return src, nil
}

// buildFrom assembles the pipeline over an opened input, which it closes
// when it fails. top is false for an overlay, whose env is the parent's; a
// top-level image may be given its env too.
//
// encoder, when set, is the format whose encoder the pixels go straight to:
// if it takes the YCbCr of a JPEG as it is (see output.go's takesYCbCr),
// the decoder hands it out unconverted.
func (m *Image) buildFrom(env *pipeline.Env, top bool, f *input, format string, sizeOnly bool, encoder string) (pipeline.Source, io.Closer, string, pipeline.Meta, error) {
	var none pipeline.Meta
	if env == nil {
		env = m.newEnv()
	}
	if encoder == "png" {
		if po, err := optionsOf[PNGOptions](m.options, encoder); err == nil && po.CompressionLevel == 10 {
			env.Budget.LeaveFree(pngstream.Level10Bytes)
		}
	}
	src, err := m.decode(env, f, format)
	if err != nil {
		return nil, nil, "", none, err
	}
	meta := pipeline.MetaOf(src)
	r := &run{exifOrient: pipeline.ExifOrientation(meta.Exif), sizing: sizeOnly, maxPixels: m.outputLimit(), hooks: m.hooks}
	// A JPEG that the chain starts by reducing to half its size or less
	// can be made smaller while it is decoded, when the resize allows it.
	// Also when only the size is wanted: with MethodLibvips the size of
	// the result depends on it. Nothing is decoded yet.
	var pre preShrunk
	// hinted: the decoder was told something for this recipe that pre does
	// not record (a size to decode at, strips to hand out unconverted): the
	// image decoded again without it would not be the same.
	hinted := false
	if format == "jpeg" {
		// With hooks the steps are done as written: only a resize that
		// comes first can have the decoder's help.
		if z, turn, ok := firstResize(m.chain, r); ok && (z.spec.o.FastShrinkOnLoad || z.spec.o.Method == MethodLibvips || z.spec.autoShrink()) && (len(m.hooks) == 0 || turn == ops.Upright && len(m.chain) > 0 && isResize(m.chain[0])) {
			var k int
			switch {
			case z.spec.o.Method == MethodPillow:
				k = pillowDraft(src, z.spec, turn)
			case z.spec.autoShrink():
				// Not asked for: as far as leaves the resize a reduction of 2.
				k = shrinkFactor(src, z.spec, turn, 2)
			case z.spec.o.Method != MethodLibvips:
				k = shrinkFactor(src, z.spec, turn, 1)
			case autoTurns(m.chain[:firstResizeAt(m.chain, r)]):
				// sharp reduces a JPEG as it decodes it unless it turns
				// it first.
				k = vipsShrinkOnLoad(src, z.spec, turn)
			}
			if k > 1 {
				pre = preShrunk{orig: src.Bounds().Size(), k: k}
				// The decoder reduces the blocks as it decodes them;
				// failing that, the decoded pixels are averaged.
				shrunk := false
				if z.spec.o.Method == MethodLibvips || z.spec.o.Method == MethodPillow {
					// libvips' decoder, and Pillow's, is libjpeg: its
					// scaled decoding.
					j, ok := src.(interface{ ShrinkOnLoadLibjpeg(k int) bool })
					shrunk = ok && j.ShrinkOnLoadLibjpeg(k)
				} else if j, ok := src.(interface{ ShrinkOnLoad(k int) bool }); ok {
					shrunk = j.ShrinkOnLoad(k)
				}
				if shrunk {
					if z.spec.o.Method == MethodDefault {
						// The resize scales the planes as they are
						// decoded.
						if j, ok := src.(interface{ KeepYCbCr() }); ok {
							j.KeepYCbCr()
						}
						if j, ok := src.(interface {
							Subsampling() (image.YCbCrSubsampleRatio, bool, bool)
						}); ok {
							pre.ratio, pre.gray, pre.planes = j.Subsampling()
						}
					}
				} else {
					// resize.Shrink averages the decoder's YCbCr.
					if j, ok := src.(interface{ KeepYCbCr() }); ok {
						j.KeepYCbCr()
					}
					small, err := resize.Shrink(src, k)
					if err != nil {
						src.Close()
						f.Close()
						return nil, nil, "", none, err
					}
					src = small
				}
			}
		}
	}
	if format == "webp" {
		// With FastShrinkOnLoad libwebp scales a WebP as it decodes it.
		if z, turn, ok := firstResize(m.chain, r); ok && (z.spec.o.FastShrinkOnLoad || z.spec.autoShrink()) && (len(m.hooks) == 0 || turn == ops.Upright && len(m.chain) > 0 && isResize(m.chain[0])) {
			j, can := src.(interface{ ScaleOnLoad(w, h int) bool })
			switch {
			case !can:
			case z.spec.o.Method == MethodLibvips && autoTurns(m.chain[:firstResizeAt(m.chain, r)]):
				// As sharp (see vipsWebPScale).
				if w, h := vipsWebPScale(src, z.spec, turn); w > 0 && j.ScaleOnLoad(w, h) {
					hinted = true
				}
			case z.spec.o.Method == MethodDefault && !z.spec.o.LinearLight && storedModel(src) == color.YCbCrModel:
				// Only a lossy WebP without alpha: libwebp scales the
				// colours of one with alpha without weighing them by it,
				// and decoding a lossless one takes most of the time.
				orig := src.Bounds().Size()
				if w, h := webpScale(src, z.spec, turn); w > 0 && j.ScaleOnLoad(w, h) {
					pre = preShrunk{orig: orig, whole: true}
				}
			}
		}
	}
	if format == "tiff" {
		// With FastShrinkOnLoad a pyramid's level is read instead of the
		// image, the smallest that is at least the size the resize scales
		// to, as libvips' thumbnail picks one.
		if z, turn, ok := firstResize(m.chain, r); ok && (z.spec.o.FastShrinkOnLoad || z.spec.autoShrink()) && z.spec.o.Method == MethodDefault && !z.spec.o.LinearLight && (len(m.hooks) == 0 || turn == ops.Upright && len(m.chain) > 0 && isResize(m.chain[0])) {
			if j, can := src.(interface{ UseLevel(w, h int) bool }); can {
				b := src.Bounds()
				dw, dh := z.spec.target(turn.Size(b.Dx(), b.Dy()))
				iw, ih := turn.Size(dw, dh)
				// Not asked for: a level of twice the size, at least.
				lw, lh := iw, ih
				if !z.spec.o.FastShrinkOnLoad {
					lw, lh = 2*iw, 2*ih
				}
				if r.fits(dw, dh) == nil && iw > 0 && ih > 0 && j.UseLevel(lw, lh) {
					pre = preShrunk{orig: b.Size(), whole: true}
				}
			}
		}
	}
	if format == "svg" {
		// A vector is drawn at the size the resize scales to, sharp at any
		// size, rather than drawn at its own and resampled.
		if z, turn, ok := firstResize(m.chain, r); ok && z.spec.o.Method == MethodDefault && !z.spec.o.LinearLight && (len(m.hooks) == 0 || turn == ops.Upright && len(m.chain) > 0 && isResize(m.chain[0])) {
			if j, can := src.(interface{ ScaleOnLoad(w, h int) bool }); can {
				b := src.Bounds()
				dw, dh := z.spec.target(turn.Size(b.Dx(), b.Dy()))
				iw, ih := turn.Size(dw, dh)
				if r.fits(dw, dh) == nil && iw > 0 && ih > 0 && j.ScaleOnLoad(iw, ih) {
					pre = preShrunk{orig: b.Size(), whole: true, exact: true}
				}
			}
		}
	}
	// A CMYK image is turned into sRGB through its colour profile as soon
	// as it is decoded, as sharp does; a file without one (or with one that
	// cannot be read, or not a CMYK one) through libvips's CMYK profile, as
	// libvips and sharp take it. An image made in memory without a profile
	// keeps the values color.CMYK gives.
	var cmyk *iccprof.Transform // to sRGB, when the image is CMYK
	if (!sizeOnly || sizedByPixels(m.chain)) && src.ColorModel() == color.CMYKModel {
		p, err := iccprof.Parse(meta.ICC)
		if err != nil || p.Channels() != 4 {
			p = nil
			if format != generated {
				p = iccprof.DefaultCMYK()
			}
		}
		if p != nil {
			cmyk = p.ToSRGB()
			src = ops.CMYKToSRGB(src, cmyk)
			meta.ICC = nil
		}
	}
	if format == "jpeg" && encoder != "" && pre.k <= 1 && m.untouched(r) {
		if j, ok := src.(interface {
			KeepYCbCr()
			Subsampling() (image.YCbCrSubsampleRatio, bool, bool)
		}); ok {
			if in, grey, ok := j.Subsampling(); ok && !grey && m.takesYCbCr(encoder, in) {
				j.KeepYCbCr()
				hinted = true
			}
		}
	} else if b := src.Bounds(); format == "jpeg" && encoder != "" && pre.k <= 1 && m.onlyTurns(r) && b.Dx()%2 == 0 && b.Dy()%2 == 0 {
		// Turned and nothing else, for an encoder that takes YCbCr: a 4:2:0
		// image with even sides is turned as it is, its 2×2 blocks moved
		// (ops.Orient), so the decoder hands it out unconverted: half the
		// bytes to store for the turn, no conversion to RGB and back, and
		// the colour samples of the file read in the file written.
		if j, ok := src.(interface {
			KeepYCbCr()
			Subsampling() (image.YCbCrSubsampleRatio, bool, bool)
		}); ok {
			if in, grey, ok := j.Subsampling(); ok && !grey && in == image.YCbCrSubsampleRatio420 && m.takesYCbCr(encoder, in) {
				j.KeepYCbCr()
				hinted = true
			}
		}
	}
	// Overlays alone on a JPEG for the JPEG encoder, taking its YCbCr: the
	// bands no overlay reaches go on as they were decoded, not converted to
	// RGB and back (each Composite asks for its rows, see compositeOp).
	// Not for WebP, whose encoder decides by the first strip how to convert
	// them all, nor with MaxFileSize or MinSSIM, which record the strips
	// of one type.
	if format == "jpeg" && encoder == "jpeg" && m.maxBytes == 0 && m.minSSIM == 0 && pre.k <= 1 && m.onlyOverlays(r) {
		if j, ok := src.(interface {
			ConvertRows(y0, y1 int) bool
			Subsampling() (image.YCbCrSubsampleRatio, bool, bool)
		}); ok {
			if in, grey, ok := j.Subsampling(); ok && !grey && m.takesYCbCr(encoder, in) && j.ConvertRows(0, 0) {
				r.rgbRows = j
			}
		}
	}
	if (top || sizeOnly) && m.ctx != nil {
		src = &cancelable{src, m.ctx}
	}
	var late *lateSource
	if n := m.threadCount(); top && n > 2 && r.rgbRows != nil {
		// Overlays alone: whether they take enough work for a core of
		// their own is known once they are set up, below.
		late = &lateSource{src}
		src = late
	} else if top && n >= 2 {
		src = pipeline.Async(src)
	}
	// An operation that has to see the whole image before it makes any of
	// it (Trim, Normalize, AutoContrast, Equalize, Enhance) can read the
	// decoder's image twice instead of keeping a copy of it in working
	// storage, four bytes a pixel, when the input can be decoded again: a
	// file or bytes of one of the formats below, decoded as it is stored.
	// The second decoding takes about as long as writing and reading the
	// copy did. Only the first operation gets the decoder's image itself.
	if top && !sizeOnly && len(m.hooks) == 0 && len(m.chain) > 0 && pre == (preShrunk{}) && !hinted && r.rgbRows == nil && decodesTwice[format] && f.again() != nil {
		threads := m.threadCount()
		env.SetRestart(src, func() (pipeline.Source, error) {
			s, err := m.decode(env, f.again(), format)
			if err != nil {
				return nil, err
			}
			if cmyk != nil {
				s = ops.CMYKToSRGB(s, cmyk)
			}
			if m.ctx != nil {
				s = &cancelable{s, m.ctx}
			}
			if threads >= 2 {
				s = pipeline.Async(s)
			}
			return s, nil
		})
	}
	func() {
		// On a panic the chain closes itself (applyOps); the input too.
		defer func() {
			if v := recover(); v != nil {
				f.Close()
				panic(v)
			}
		}()
		src, err = applyOps(m.chain, src, r, pre)
	}()
	if late != nil && err == nil && r.overlayWork {
		late.Source = pipeline.Async(late.Source)
	}
	if err != nil {
		src.Close()
		f.Close()
		return nil, nil, "", none, err
	}
	return src, f, format, meta, nil
}

// decodesTwice are the formats whose images are read twice rather than
// copied to working storage (see buildFrom): those decoded at some tens of
// megapixels a second or more.
var decodesTwice = map[string]bool{"jpeg": true, "png": true, "webp": true, "gif": true, "bmp": true, "tiff": true, "qoi": true, "tga": true, "pnm": true}

// Metadata reads the header of the input and reports what the file is: its
// format, its size as stored, whether it has transparency, its EXIF
// orientation and whether it carries a colour profile or an EXIF block.
// The pixels are not decoded, and the operations of the recipe play no
// part: OutputSize tells what they lead to.
//
// This is also the cheap way to check an upload: a file that is not an
// image this package reads gives an ErrFormat, one with too many pixels an
// ErrPixelLimit. (Damage further inside the file only shows when the
// pixels are decoded.)
func (m *Image) Metadata() (info Info, err error) {
	defer guard(&err)
	if m.err != nil {
		return Info{}, m.err
	}
	f, format, err := m.openInput()
	if err != nil {
		return Info{}, err
	}
	src, err := m.decode(m.newEnv(), f, format)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	defer src.Close()
	if format == generated {
		format = f.kind
	}
	b, meta := src.Bounds(), pipeline.MetaOf(src)
	kind, bits := colorOf(storedModel(src))
	return Info{Format: format, Width: b.Dx(), Height: b.Dy(), HasAlpha: !pipeline.IsOpaque(src), Color: kind, Bits: bits,
		Orientation: pipeline.ExifOrientation(meta.Exif), HasICC: len(meta.ICC) > 0, HasExif: len(meta.Exif) > 0,
		HasXmp: len(meta.Xmp) > 0, HasIptc: len(meta.Iptc) > 0, Density: meta.Density}, nil
}

// storedModel is how the pixels of src, as decode gives it, are stored: a
// decoder that converts them (lossy WebP's Y'CbCr into RGB) tells.
func storedModel(src pipeline.Source) color.Model {
	inner := src
	if d, ok := src.(*decoded); ok {
		inner = d.Source
	}
	if s, ok := inner.(interface{ StoredColorModel() color.Model }); ok {
		return s.StoredColorModel()
	}
	return src.ColorModel()
}

// colorOf names how a colour model stores a pixel, and with how many bits
// a channel.
func colorOf(m color.Model) (kind string, bits int) {
	if _, ok := m.(color.Palette); ok {
		return "palette", 8
	}
	switch m {
	case color.GrayModel:
		return "gray", 8
	case color.Gray16Model:
		return "gray", 16
	case color.YCbCrModel, color.NYCbCrAModel:
		return "ycbcr", 8
	case color.CMYKModel:
		return "cmyk", 8
	case color.RGBA64Model, color.NRGBA64Model:
		return "rgb", 16
	}
	return "rgb", 8
}

// OutputSize reports the width and height the result will have, after
// every operation of the recipe. The pixels are not decoded unless they
// may decide the size, as with Trim and with an operation of the caller's
// (Pipe, RegisterOperation). The operations before these are then done:
// for Trim all pixels are read; for an operation of the caller's only if
// it reads them when it is set up, or one before it does, as Normalize.
// An operation with another image that can be read only once (FromReader)
// is left out, as that image would be used up: where it changes what is
// cropped, the size reported is not that of the result.
func (m *Image) OutputSize() (width, height int, err error) {
	defer guard(&err)
	return m.size(nil)
}

// size is OutputSize, for an overlay with the parent's env (nil for a
// top-level image).
func (m *Image) size(env *pipeline.Env) (width, height int, err error) {
	src, closer, _, _, err := m.build(env, true)
	if err != nil {
		return 0, 0, err
	}
	defer closer.Close()
	defer src.Close()
	b := src.Bounds()
	return b.Dx(), b.Dy(), nil
}

// guard turns a panic into the error of a run: see pipeline.PanicError.
// Every method that runs a recipe defers it.
func guard(err *error) {
	if v := recover(); v != nil {
		if p, ok := v.(*pipeline.PanicError); ok { // raised again by Parallel
			*err = p
			return
		}
		*err = &pipeline.PanicError{Value: v, Stack: debug.Stack()}
	}
}

// ended makes the error of a run that its context ended the context's own,
// without what the stages it came through put around it (see WithContext).
func (m *Image) ended(err *error) {
	if *err == nil || m.ctx == nil {
		return
	}
	if e := m.ctx.Err(); e != nil && errors.Is(*err, e) {
		*err = e
	}
}

// keepOpen is a source whose Close does nothing, for a stage that closes
// what it reads but is given a source it does not own.
type keepOpen struct{ pipeline.Source }

func (k keepOpen) Close() error { return nil }

func (k keepOpen) Env() *pipeline.Env { return pipeline.EnvOf(k.Source) }

func (k keepOpen) Opaque() bool { return pipeline.IsOpaque(k.Source) }

// onBlack is src laid on black where it may be transparent; done gives back
// the memory that takes, and leaves src open.
func onBlack(src pipeline.Source) (black pipeline.Source, done func()) {
	if pipeline.IsOpaque(src) {
		return src, func() {}
	}
	black = ops.Flatten(keepOpen{src}, color.Black)
	return black, func() { black.Close() }
}

// lateSource stands for a source that may be put behind another stage until
// its first strip is asked for.
type lateSource struct{ pipeline.Source }

func (l *lateSource) Env() *pipeline.Env { return pipeline.EnvOf(l.Source) }

func (l *lateSource) Opaque() bool { return pipeline.IsOpaque(l.Source) }

// readOnce is the source an encoder reads. Once its last strip has been
// read it closes the stages it comes from: an encoder that goes on then (one
// that keeps the whole image, to try settings on it or to go through it
// again) does so without their buffers, and with their cores, free of them,
// as helpers (pipeline.Env.AddHelpers).
type readOnce struct {
	pipeline.Source // nil once closed
	env             *pipeline.Env
	free            int // the cores of the stages, beyond the encoder's own
	// What the source said, once it is closed.
	bounds image.Rectangle
	model  color.Model
	opaque bool
}

func (s *readOnce) Next() (image.Image, error) {
	if s.Source == nil {
		return nil, io.EOF
	}
	m, err := s.Source.Next()
	if err == io.EOF {
		s.Close()
		s.env.AddHelpers(s.free)
	}
	return m, err
}

func (s *readOnce) Close() error {
	if s.Source == nil {
		return nil
	}
	s.bounds, s.model, s.opaque = s.Source.Bounds(), s.Source.ColorModel(), pipeline.IsOpaque(s.Source)
	err := s.Source.Close()
	s.Source = nil
	return err
}

func (s *readOnce) Env() *pipeline.Env { return s.env }

func (s *readOnce) Bounds() image.Rectangle {
	if s.Source == nil {
		return s.bounds
	}
	return s.Source.Bounds()
}

func (s *readOnce) ColorModel() color.Model {
	if s.Source == nil {
		return s.model
	}
	return s.Source.ColorModel()
}

func (s *readOnce) Opaque() bool {
	if s.Source == nil {
		return s.opaque
	}
	return pipeline.IsOpaque(s.Source)
}

// cancelable is a source that ends with the context's error once the
// context is done. Its Close closes the source under it.
type cancelable struct {
	pipeline.Source
	ctx context.Context
}

func (c *cancelable) Next() (image.Image, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	return c.Source.Next()
}

func (c *cancelable) Env() *pipeline.Env { return pipeline.EnvOf(c.Source) }

func (c *cancelable) Opaque() bool { return pipeline.IsOpaque(c.Source) }
