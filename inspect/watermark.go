package inspect

import (
	"errors"
	"image"
	"image/color"
	"io"
	"runtime/debug"

	"github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/internal/watermark"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// ReadWatermark looks for a mark hidden with Image.InvisibleWatermark and
// the same key, and returns its bytes; false when there is none, or it is
// too damaged to read. What is returned is practically never a wrong mark:
// each of the seven and a half thousand or so readings a search tries at most
// is checked against a 32-bit CRC of the key and the bytes (about one chance
// in half a million for a picture without a mark). The original is not
// needed.
//
// The picture may have been saved again, resized, cropped (it must keep
// about two of the mark's repeats each way, a small picture's fewer),
// turned by any angle, made lighter or darker, screenshotted, and, for
// WatermarkScreen, photographed off a screen: the mark's own reference
// tells its size and angle, and where its tiles start, region by region
// for a photograph's perspective.
// Crop a photograph to the screen first for the best chance. A mark of
// WatermarkFast, which survives less, is looked for too, but only after the
// others: where every mark is of that kind, ReadWatermarkFast is far quicker
// and takes far less memory.
//
// A picture larger than 1024 pixels on its shorter side (or 2048 on its
// longer) is reduced first. For one of 3000 x 2000 the search takes about
// 0.2 seconds when the mark is there (one when it is not, or longer where it
// is badly damaged: more ways are tried, in more places, and a picture in
// colour is read again with its brightness less what its colour explains)
// and, the program included, 31MB at its peak, 38MB without a mark. It
// shares its work with the cores img may use (Threads, SetDefaultThreads),
// finding the same: with 8, about 0.12 and 0.41 seconds, and up to 51MB.
// The operations of img, if it has any, are run first.
func ReadWatermark(img *goimgtools.Image, key string) ([]byte, bool, error) {
	if img == nil {
		return nil, false, errors.New("goimgtools/inspect: ReadWatermark needs an image")
	}
	w, h, err := img.Clone().OutputSize()
	if err != nil {
		return nil, false, err
	}
	m := img.Clone()
	if s := min(1, float64(watermark.WorkingSide)/float64(min(w, h)), float64(2*watermark.WorkingSide)/float64(max(w, h))); s < 1 {
		m.Resize(max(1, int(float64(float64(w)*s)+0.5)), max(1, int(float64(float64(h)*s)+0.5)), goimgtools.ResizeOptions{
			Fit: goimgtools.FitFill, Kernel: goimgtools.KernelBox, Method: goimgtools.MethodPillow, FastShrinkOnLoad: true})
	}
	k := watermark.NewKey(key)
	// pass takes the brightness from the strips as they come (with colour,
	// blue and red less the brightness too: see luma), held against the
	// memory limit, and looks for the mark in it; the picture itself is not
	// kept. colour tells whether the picture has any.
	pass := func(withColour bool) (payload []byte, found, colour bool, err error) {
		src, err := m.Stream(nil)
		if err != nil {
			return nil, false, false, err
		}
		defer func() { src.Close() }()
		b := src.Bounds()
		lw, lh := b.Dx(), b.Dy()
		env := pipeline.EnvOf(src)
		colour = src.ColorModel() != color.GrayModel && src.ColorModel() != color.Gray16Model
		// The brightness and the first pass of the search, four bytes a
		// pixel each.
		need := int64(8) * int64(lw) * int64(lh)
		if withColour {
			// The colour is read where the limit leaves room for it, with
			// the brightness once more: blue and red, four bytes each, of
			// which the search then takes one for its first pass.
			need = need / 2 * 3
			if !colour || env.Budget.Reserve(need, "the brightness and colour of the picture (ReadWatermark)") != nil {
				return nil, false, colour, nil
			}
		} else if err := env.Budget.Reserve(need, "the brightness of the picture (ReadWatermark)"); err != nil {
			return nil, false, colour, err
		}
		defer env.Budget.Release(need)
		l := make([]float32, lw*lh)
		// The colour in storage the search then takes over (see
		// watermark.ChromaStore).
		var chroma, cb, cr []float32
		if withColour {
			chroma, cb, cr = watermark.ChromaStore(lw * lh)
		}
		for {
			strip, err := src.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, false, colour, err
			}
			sb := strip.Bounds()
			o := (sb.Min.Y - b.Min.Y) * lw
			if withColour {
				luma(l[o:], cb[o:], cr[o:], lw, strip)
			} else {
				luma(l[o:], nil, nil, lw, strip)
			}
		}
		if withColour {
			if !watermark.CleanChroma(l, cb, cr, lw, lh) {
				return nil, false, colour, nil
			}
			cb, cr = nil, nil
		}
		// The search shares its work with the cores the image may use
		// (Threads, SetDefaultThreads); what it finds does not depend on them.
		var par watermark.Parallel
		if env.Helpers() > 0 {
			par = env.Parallel
		}
		payload, found = watermark.DetectInPlace(l, chroma, lw, lh, k, par, func() bool { return env.Err() != nil })
		if !found {
			err = env.Err() // cancelled, the search ends early
		}
		return payload, found, colour, err
	}
	payload, ok, colour, err := pass(false)
	if err != nil || ok {
		return payload, ok, err
	}
	// A fast mark, in the picture's own size; not where the limit leaves no
	// room for it.
	payload, ok, err = readFast(img, key)
	if errors.Is(err, goimgtools.ErrMemoryLimit) {
		payload, ok, err = nil, false, nil
	}
	if err != nil || ok || !colour {
		return payload, ok, err
	}
	// Not found, the brightness is read again less what its colour explains
	// (see watermark.CleanChroma): more is read cropped and turned, less
	// after a camera's white balance, so both are tried. The picture is read
	// a second time for it rather than its colour kept through the first
	// search, a picture's worth of memory more all along (what is read is the
	// same). What the first search left is collected first and its memory
	// given back (why: see detect in internal/watermark).
	debug.FreeOSMemory()
	payload, ok, _, err = pass(true)
	return payload, ok, err
}

// ReadWatermarkFast looks for a mark hidden with Image.InvisibleWatermark,
// the kind WatermarkFast and the same key, and returns its bytes; false when
// there is none, or it is too damaged to read. It takes less than a tenth of
// ReadWatermark's time: the picture is read from the top only as far as it
// needs, at most 12 pieces of 256 x 256 pixels (four side by side) of its
// first 768 rows or, where it is narrower, further down; the rest is not
// decoded, so damage there is not reported. It holds about 1MB, however
// large the picture.
//
// The picture may have been saved again as JPEG or WebP and cropped (to about
// 300 x 300 pixels, less where it was not compressed), but not resized or
// turned. What is returned is practically never a wrong mark (about one
// chance in three million for a picture without a mark; see ReadWatermark).
// The operations of img, if it has any, are run first.
func ReadWatermarkFast(img *goimgtools.Image, key string) ([]byte, bool, error) {
	if img == nil {
		return nil, false, errors.New("goimgtools/inspect: ReadWatermarkFast needs an image")
	}
	return readFast(img, key)
}

func readFast(img *goimgtools.Image, key string) ([]byte, bool, error) {
	src, err := img.Clone().Stream(nil)
	if err != nil {
		return nil, false, err
	}
	defer src.Close()
	b := src.Bounds()
	if b.Dx() < 32 || b.Dy() < 32 {
		return nil, false, nil
	}
	budget := pipeline.EnvOf(src).Budget
	if err := budget.Reserve(watermark.FastReaderBytes, "pieces of the picture (ReadWatermarkFast)"); err != nil {
		return nil, false, err
	}
	defer budget.Release(watermark.FastReaderBytes)
	r := watermark.NewFastReader(watermark.NewKey(key), b.Dx(), b.Dy())
	for {
		strip, err := src.Next()
		if err == io.EOF {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		for y := strip.Bounds().Min.Y; y < strip.Bounds().Max.Y; y++ {
			for i := range r.Windows() {
				x, to := r.Piece(i)
				luma8(to, strip, b.Min.X+x, y)
			}
			if payload, found, more := r.Next(); found || !more {
				return payload, found, nil
			}
		}
	}
}

// luma8 writes the brightness, as luma has it, of the pixels of pic from (x,
// y) on to to.
func luma8(to []uint8, pic image.Image, x, y int) {
	of := func(r, g, b uint32) uint8 { return uint8((19595*r + 38470*g + 7471*b + 1<<15) >> 16) }
	switch p := pic.(type) {
	case *image.NRGBA:
		px := p.Pix[p.PixOffset(x, y):][:4*len(to)]
		for i := range to {
			q := px[4*i : 4*i+3 : 4*i+3]
			to[i] = of(uint32(q[0]), uint32(q[1]), uint32(q[2]))
		}
		return
	case *image.RGBA:
		px := p.Pix[p.PixOffset(x, y):][:4*len(to)]
		for i := range to {
			q := px[4*i : 4*i+4 : 4*i+4]
			r, g, b, a := uint32(q[0]), uint32(q[1]), uint32(q[2]), uint32(q[3])
			if a > 0 && a < 255 {
				// Back to the colours as they are.
				r, g, b = min(255, r*255/a), min(255, g*255/a), min(255, b*255/a)
			}
			to[i] = of(r, g, b)
		}
		return
	case *image.Gray:
		copy(to, p.Pix[p.PixOffset(x, y):][:len(to)])
		return
	}
	for i := range to {
		r, g, b, a := pic.At(x+i, y).RGBA()
		if a > 0 && a < 0xffff {
			r, g, b = r*0xffff/a, g*0xffff/a, b*0xffff/a
		}
		to[i] = of(min(r, 0xffff)>>8, min(g, 0xffff)>>8, min(b, 0xffff)>>8)
	}
}

// luma writes the brightness of each pixel of pic, 0 to 255, of the
// colours as they are (transparency left aside), to l, in rows of w, and,
// when cb and cr are not nil, blue and red less the brightness to them.
func luma(l, cb, cr []float32, w int, pic image.Image) {
	b := pic.Bounds()
	h := b.Dy()
	put := func(i int, r, g, bl float64) {
		v := float64(0.299*r) + float64(0.587*g) + float64(0.114*bl)
		l[i] = float32(v)
		if cb != nil {
			cb[i], cr[i] = float32(bl-v), float32(r-v)
		}
	}
	switch p := pic.(type) {
	case *image.NRGBA:
		for y := range h {
			row := p.Pix[y*p.Stride:]
			for x := range w {
				put(y*w+x, float64(row[4*x]), float64(row[4*x+1]), float64(row[4*x+2]))
			}
		}
	case *image.Gray:
		for y := range h {
			for x := range w {
				l[y*w+x] = float32(p.Pix[y*p.Stride+x])
				if cb != nil {
					cb[y*w+x], cr[y*w+x] = 0, 0
				}
			}
		}
	default:
		for y := range h {
			for x := range w {
				r, g, bl, a := pic.At(b.Min.X+x, b.Min.Y+y).RGBA()
				if a > 0 && a < 0xffff {
					// Back to the colours as they are.
					r, g, bl = r*0xffff/a, g*0xffff/a, bl*0xffff/a
				}
				put(y*w+x, float64(r)/257, float64(g)/257, float64(bl)/257)
			}
		}
	}
}
