package tests

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"

	xtiff "golang.org/x/image/tiff"

	. "github.com/whhhh1500/goimgtools"
)

// TestTIFFPaletteAlpha: a TIFF palette has no alpha, so a paletted PNG or
// GIF with transparency is written as RGBA, with its pixels as they are
// (colour and alpha), whatever the compression, the threads and the place it
// is written to. One without transparency keeps its palette.
func TestTIFFPaletteAlpha(t *testing.T) {
	picture := func(w, h int, pal color.Palette) *image.Paletted {
		m := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				m.SetColorIndex(x, y, uint8((x/9+y/7+x*y/977)%len(pal)))
			}
		}
		return m
	}
	soft := color.Palette{color.NRGBA{0, 0, 0, 0}, color.NRGBA{30, 60, 220, 128}, color.NRGBA{200, 10, 10, 255}, color.NRGBA{250, 240, 30, 1}, color.NRGBA{9, 130, 60, 254}}
	hard := color.Palette{color.RGBA{220, 30, 60, 255}, color.RGBA{}, color.RGBA{10, 20, 30, 255}}
	gifOf := func(m *image.Paletted) []byte {
		var buf bytes.Buffer
		if err := gif.Encode(&buf, m, nil); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	ops := map[string]struct {
		do   func(*Image) *Image
		from func(x, y, h int) (int, int)
		size func(w, h int) (int, int)
	}{
		"as it is": {func(m *Image) *Image { return m }, func(x, y, h int) (int, int) { return x, y }, func(w, h int) (int, int) { return w, h }},
		"crop":     {func(m *Image) *Image { return m.Crop(11, 5, 60, 40) }, func(x, y, h int) (int, int) { return x + 11, y + 5 }, func(w, h int) (int, int) { return 60, 40 }},
		"flip":     {func(m *Image) *Image { return m.Flip() }, func(x, y, h int) (int, int) { return x, h - 1 - y }, func(w, h int) (int, int) { return w, h }},
	}
	// The larger is more than a strip (1MB) of RGBA and less than one of
	// indices.
	for name, in := range map[string]struct {
		m    *image.Paletted
		data func(*image.Paletted) []byte
	}{
		"png":       {picture(97, 61, soft), func(m *image.Paletted) []byte { return pngBytes(t, m) }},
		"large png": {picture(800, 600, soft), func(m *image.Paletted) []byte { return pngBytes(t, m) }},
		"gif":       {picture(97, 61, hard), gifOf},
	} {
		data := in.data(in.m)
		rgba := image.NewNRGBA(in.m.Rect)
		for y := 0; y < rgba.Rect.Dy(); y++ {
			for x := 0; x < rgba.Rect.Dx(); x++ {
				rgba.Set(x, y, in.m.At(x, y))
			}
		}
		for opName, op := range ops {
			for _, o := range []TIFFOptions{{}, {Compression: TIFFDeflate}, {Compression: TIFFDeflate, Predictor: true}, {Compression: TIFFLZW, Predictor: true}} {
				var first []byte
				for _, threads := range []int{1, 6} {
					what := fmt.Sprintf("%s, %s, %+v, %d threads", name, opName, o, threads)
					out := must(op.do(FromBytes(data)).TIFF(o).Threads(threads).ToBytes())
					if first == nil {
						first = out
						if !bytes.Equal(out, must(op.do(FromImage(rgba)).TIFF(o).Threads(threads).ToBytes())) {
							t.Errorf("%s: not the file of the same pixels as RGBA", what)
						}
					} else if !bytes.Equal(out, first) {
						t.Errorf("%s: another file than with one thread", what)
					}
					path := filepath.Join(t.TempDir(), "out.tiff")
					if err := op.do(FromBytes(data)).TIFF(o).Threads(threads).ToFile(path); err != nil {
						t.Fatalf("%s: %v", what, err)
					}
					file, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					ours, err := FromBytes(file).ToImage()
					if err != nil {
						t.Fatalf("%s: %v", what, err)
					}
					theirs, err := xtiff.Decode(bytes.NewReader(out))
					if err != nil {
						t.Fatalf("%s: %v", what, err)
					}
					w, h := op.size(in.m.Rect.Dx(), in.m.Rect.Dy())
				pixels:
					for reader, got := range map[string]image.Image{"this package": ours, "x/image": theirs} {
						if got.Bounds() != image.Rect(0, 0, w, h) {
							t.Fatalf("%s: %s reads %v", what, reader, got.Bounds())
						}
						for y := 0; y < h; y++ {
							for x := 0; x < w; x++ {
								want := color.NRGBAModel.Convert(in.m.At(op.from(x, y, in.m.Rect.Dy())))
								if c := color.NRGBAModel.Convert(got.At(x, y)); c != want {
									t.Errorf("%s: %s reads %v at %d,%d, want %v", what, reader, c, x, y, want)
									break pixels
								}
							}
						}
					}
				}
			}
		}
	}

	out := must(FromBytes(pngBytes(t, picture(97, 61, color.Palette{color.Black, color.RGBA{9, 8, 7, 255}}))).TIFF().ToBytes())
	if m, err := xtiff.Decode(bytes.NewReader(out)); err != nil {
		t.Error(err)
	} else if _, ok := m.(*image.Paletted); !ok {
		t.Errorf("an opaque palette was written as %T", m)
	}
}

// TestLosslessWebPOpaque: a lossless WebP whose header says it has no alpha
// gives what the same pixels give as an opaque PNG; one with alpha keeps it.
func TestLosslessWebPOpaque(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 150, 110))
	for y := 0; y < 110; y++ {
		for x := 0; x < 150; x++ {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x*x/90 + y), uint8(x ^ y), uint8(2*y + x/3), 255})
		}
	}
	png := pngBytes(t, m)
	webp := must(FromBytes(png).WebP(WebPOptions{Lossless: true}).ToBytes())
	if info, err := FromBytes(webp).Metadata(); err != nil || info.HasAlpha || info.Color != "rgb" {
		t.Errorf("metadata %+v, %v", info, err)
	}
	for name, do := range map[string]func(*Image) *Image{
		"png":          func(m *Image) *Image { return m.PNG() },
		"tiff":         func(m *Image) *Image { return m.TIFF(TIFFOptions{Compression: TIFFDeflate}) },
		"tiled tiff":   func(m *Image) *Image { return m.TIFF(TIFFOptions{Tile: 64, Compression: TIFFJPEG}) },
		"ensure alpha": func(m *Image) *Image { return m.EnsureAlpha(0.5).PNG() },
		"blur":         func(m *Image) *Image { return m.Blur(2.71, BlurOptions{Method: MethodLibvips}).PNG() },
		"resize":       func(m *Image) *Image { return m.Resize(70, 0).PNG() },
		"libvips":      func(m *Image) *Image { return m.Resize(70, 0, ResizeOptions{Method: MethodLibvips}).PNG() },
	} {
		a, b := decodePNGOrTIFF(t, must(do(FromBytes(webp)).ToBytes())), decodePNGOrTIFF(t, must(do(FromBytes(png)).ToBytes()))
		if a.Bounds() != b.Bounds() || a.ColorModel() != b.ColorModel() {
			t.Errorf("%s: %v %T from WebP, %v %T from PNG", name, a.Bounds(), a, b.Bounds(), b)
			continue
		}
	pixels:
		for y := 0; y < a.Bounds().Dy(); y++ {
			for x := 0; x < a.Bounds().Dx(); x++ {
				if a.At(x, y) != b.At(x, y) {
					t.Errorf("%s: %v at %d,%d from WebP, %v from PNG", name, a.At(x, y), x, y, b.At(x, y))
					break pixels
				}
			}
		}
	}
	img, err := FromBytes(webp).EnsureAlpha(0.5).ToImage()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := img.At(3, 4).RGBA(); a>>8 < 127 || a>>8 > 128 {
		t.Errorf("EnsureAlpha(0.5) gives alpha %d", a>>8)
	}

	m.SetNRGBA(40, 30, color.NRGBA{1, 2, 3, 254})
	webp = must(FromImage(m).WebP(WebPOptions{Lossless: true}).ToBytes())
	if info, err := FromBytes(webp).Metadata(); err != nil || !info.HasAlpha {
		t.Errorf("with alpha: metadata %+v, %v", info, err)
	}
	if img, err = FromBytes(webp).ToImage(); err != nil || color.NRGBAModel.Convert(img.At(40, 30)) != (color.NRGBA{1, 2, 3, 254}) {
		t.Errorf("with alpha: %v, %v", img.At(40, 30), err)
	}
}

func decodePNGOrTIFF(t *testing.T, b []byte) image.Image {
	t.Helper()
	if bytes.HasPrefix(b, []byte("II*\x00")) {
		m, err := FromBytes(b).ToImage()
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	return decodePNG(t, b)
}

// TestPyramidTransparentEdges: the levels of a pyramid of a picture on a
// transparent background weigh the colours by their alpha, as libvips makes
// them: the colour of the transparent pixels (black, as most editors leave
// it) does not darken the edges of the picture read from a level.
func TestPyramidTransparentEdges(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 900, 700))
	for y := 0; y < 700; y++ {
		for x := 0; x < 900; x++ {
			// A cut-out: opaque inside, a hard edge.
			dx, dy := float64(x-450)/400, float64(y-350)/300
			if dx*dx+dy*dy < 1 {
				m.SetNRGBA(x, y, color.NRGBA{250, 240, 30, 255})
			}
		}
	}
	for _, o := range []TIFFOptions{{Pyramid: true, Compression: TIFFDeflate}, {Pyramid: true, Tile: 64, Compression: TIFFLZW, Predictor: true}} {
		pyr := must(FromImage(m).TIFF(o).ToBytes())
		for _, width := range []int{450, 225, 112} {
			// As PNG: colours not multiplied by alpha, whatever it is.
			got := decodePNG(t, must(FromBytes(pyr).Resize(width, 0, ResizeOptions{FastShrinkOnLoad: true, Kernel: KernelNearest}).PNG().ToBytes()))
			n := 0
			b := got.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					c := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
					if c.A < 64 {
						continue // the resize multiplies colours by alpha in 8 bits: too faint to tell
					}
					n++
					if c.R < 245 || c.G < 235 || c.B > 35 {
						t.Fatalf("%+v to %d: %v at %d,%d, where the picture is (250,240,30)", o, width, c, x, y)
					}
				}
			}
			if n == 0 {
				t.Fatalf("%+v to %d: nothing visible", o, width)
			}
		}
	}
}

// TestPyramidMemoryLimit: the level of a pyramid TIFF that FastShrinkOnLoad
// reads does not depend on the memory limit: under every limit, in small
// steps from too little, the resize gives the same file or ErrMemoryLimit.
func TestPyramidMemoryLimit(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 1600, 1100))
	for y := 0; y < 1100; y++ {
		for x := 0; x < 1600; x++ {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x*y/700 + x), uint8(x ^ y), uint8(x/5 + y), 255})
		}
	}
	for _, tiff := range []TIFFOptions{{Pyramid: true, Compression: TIFFDeflate}, {Pyramid: true, Tile: 128}} {
		pyr := must(FromImage(m).TIFF(tiff).ToBytes())
		for _, width := range []int{90, 180, 350, 700} {
			run := func(limit int64) ([]byte, error) {
				return FromBytes(pyr).MemoryLimit(limit).Resize(width, 0, ResizeOptions{FastShrinkOnLoad: true}).PNG(PNGOptions{CompressionLevel: 1}).ToBytes()
			}
			want := must(run(DefaultMemoryLimit))
			failed, done := 0, 0
			for limit := int64(200 << 10); limit < 12<<20; limit += limit / 50 {
				got, err := run(limit)
				switch {
				case errors.Is(err, ErrMemoryLimit):
					failed++
				case err != nil:
					t.Fatalf("%+v to %d with %d bytes: %v", tiff, width, limit, err)
				case !bytes.Equal(got, want):
					t.Errorf("%+v to %d: another file with %d bytes", tiff, width, limit)
					done++
				default:
					done++
				}
			}
			if failed == 0 || done == 0 {
				t.Errorf("%+v to %d: %d limits too low, %d not", tiff, width, failed, done)
			}
		}
	}
}

// opaquePalette is the paletted image m with the colours of its palette made
// opaque.
func opaquePalette(m image.Image) *image.Paletted {
	out := *m.(*image.Paletted)
	out.Palette = append(color.Palette(nil), out.Palette...)
	for i, c := range out.Palette {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		out.Palette[i] = color.RGBA{n.R, n.G, n.B, 255}
	}
	return &out
}
