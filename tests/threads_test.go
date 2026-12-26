package tests

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"runtime"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// collectWith runs m as a stream whose stages may share their work with
// helpers, and returns the result and what was still reserved after it.
func collectWith(t *testing.T, m *Image, limit int64, helpers int, dir string) (*image.RGBA, int64) {
	t.Helper()
	env := pipeline.NewEnv(limit, dir)
	env.SetHelpers(helpers)
	src, err := m.Stream(env)
	if err != nil {
		t.Fatal(err)
	}
	img, err := pipeline.Collect(src)
	if err != nil {
		src.Close()
		t.Fatal(err)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}
	out := image.NewRGBA(img.Bounds())
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			out.Set(x, y, img.At(x, y))
		}
	}
	return out, env.Budget.Used()
}

// TestSameWithHelpers: the operations that share their work give the same
// pixels, to the byte, however many helpers they have; also when their
// rows are kept in a temporary file; and they give back all they took.
func TestSameWithHelpers(t *testing.T) {
	images := map[string][]byte{
		"photo 700x300":       pngBytes(t, photoLike(700, 300)),
		"wide 3000x40":        pngBytes(t, photoLike(3000, 40)),
		"tall 300x1000":       pngBytes(t, photoLike(300, 1000)),
		"translucent 400x150": pngBytes(t, testutil.Images(400, 150)["nrgba"]),
		"narrow 9x200":        pngBytes(t, photoLike(9, 200)),
	}
	ops := map[string]func(*Image) *Image{
		"blur 0.7":   func(m *Image) *Image { return m.Blur(0.7) },
		"blur 3":     func(m *Image) *Image { return m.Blur(3) },
		"blur 40":    func(m *Image) *Image { return m.Blur(40) },
		"blur 600":   func(m *Image) *Image { return m.Blur(600) },
		"kernel 0.7": func(m *Image) *Image { return m.Blur(0.7, BlurOptions{Method: MethodLibvips}) },
		"kernel 12":  func(m *Image) *Image { return m.Blur(12, BlurOptions{Method: MethodLibvips}) },
		"kernel 5, 0.001": func(m *Image) *Image {
			return m.Blur(5, BlurOptions{Method: MethodLibvips, MinAmplitude: 0.001})
		},
		"kernel 400":   func(m *Image) *Image { return m.Blur(400, BlurOptions{Method: MethodLibvips}) },
		"unsharp 2":    func(m *Image) *Image { return m.Sharpen(SharpenOptions{Sigma: 2, Amount: 1.2, Threshold: 2}) },
		"unsharp 25":   func(m *Image) *Image { return m.Sharpen(SharpenOptions{Sigma: 25}) },
		"mild sharpen": func(m *Image) *Image { return m.Sharpen() },
		"resize libvips down": func(m *Image) *Image {
			return m.Resize(97, 0, ResizeOptions{Kernel: KernelLanczos3, Method: MethodLibvips})
		},
		"resize libvips up and down": func(m *Image) *Image {
			return m.Resize(1100, 70, ResizeOptions{Fit: FitFill, Kernel: KernelMitchell, Method: MethodLibvips})
		},
		"enhance sharpness":  func(m *Image) *Image { return m.Enhance(EnhanceSharpness, 1.8) },
		"filter emboss":      func(m *Image) *Image { return m.Filter(FilterEmboss) },
		"filter smooth more": func(m *Image) *Image { return m.Filter(FilterSmoothMore) },
		"enhance contrast":   func(m *Image) *Image { return m.Enhance(EnhanceContrast, 0.6) },
		"equalize":           func(m *Image) *Image { return m.Equalize() },
		"autocontrast":       func(m *Image) *Image { return m.AutoContrast(AutoContrastOptions{CutoffLow: 2, CutoffHigh: 3}) },
		"resize pillow down": func(m *Image) *Image {
			return m.Resize(97, 0, ResizeOptions{Kernel: KernelLanczos3, Method: MethodPillow})
		},
		"resize pillow up and down": func(m *Image) *Image {
			return m.Resize(1100, 70, ResizeOptions{Fit: FitFill, Kernel: KernelHamming, Method: MethodPillow})
		},
		"resize pillow nearest": func(m *Image) *Image {
			return m.Resize(31, 0, ResizeOptions{Kernel: KernelNearest, Method: MethodPillow})
		},
		"resize libvips nearest": func(m *Image) *Image {
			return m.Resize(31, 0, ResizeOptions{Kernel: KernelNearest, Method: MethodLibvips})
		},
		"sharpen lightness": func(m *Image) *Image {
			return m.Sharpen(SharpenOptions{Sigma: 1.3, Method: MethodLibvips})
		},
		"modulate":  func(m *Image) *Image { return m.Modulate(1.1, 1.4, 33) },
		"median 5":  func(m *Image) *Image { return m.Median(5) },
		"rank 5, 3": func(m *Image) *Image { return m.Rank(5, 3) },
		"dilate 2":  func(m *Image) *Image { return m.Dilate(2) },
		"erode 30":  func(m *Image) *Image { return m.Erode(30) },
		"resize in linear light": func(m *Image) *Image {
			return m.Resize(1100, 37, ResizeOptions{Fit: FitFill, LinearLight: true})
		},
		"clahe": func(m *Image) *Image { return m.CLAHE(CLAHEOptions{Width: 17, Height: 12}) },
		"convolve": func(m *Image) *Image {
			return m.Convolve(Convolution{Width: 3, Height: 3, Weights: []float64{1, 2, 1, 2, 4, 2, 1, 2, 1}})
		},
		"normalize, tint": func(m *Image) *Image { return m.Normalize().Tint(color.RGBA{200, 100, 0, 255}) },
		"channels": func(m *Image) *Image {
			return m.Recomb([][]float64{{0.4, 0.6, 0}, {0, 1, 0}, {0.2, 0.2, 0.6}}).Unflatten().ExtractChannel(ChannelAlpha)
		},
		"rotate 30":    func(m *Image) *Image { return m.Rotate(30, RotateOptions{Background: color.White}) },
		"affine":       func(m *Image) *Image { return m.Affine(0.9, 0.35, -0.2, 1.1, AffineOptions{OutputX: 3.5}) },
		"affine clear": func(m *Image) *Image { return m.Affine(1.2, 0, 0, 0.8, AffineOptions{Background: color.Transparent}) },
		"affine bicubic": func(m *Image) *Image {
			return m.Affine(0.7, -0.5, 0.5, 0.7, AffineOptions{Interpolator: InterpolateBicubic, Background: color.Transparent})
		},
		"rotate -77.7":     func(m *Image) *Image { return m.Rotate(-77.7, RotateOptions{Background: color.Transparent}) },
		"blur, rotate, sh": func(m *Image) *Image { return m.Blur(1.5).Rotate(12).Sharpen() },
	}
	dir := t.TempDir()
	for iname, in := range images {
		for oname, op := range ops {
			want, used := collectWith(t, op(FromBytes(in)), 256<<20, 0, dir)
			if used != 0 {
				t.Errorf("%s, %s: %d bytes still reserved", iname, oname, used)
			}
			for _, c := range []struct {
				helpers int
				limit   int64
			}{{1, 256 << 20}, {3, 256 << 20}, {7, 256 << 20}, {3, 6 << 20}} {
				got, used := collectWith(t, op(FromBytes(in)), c.limit, c.helpers, dir)
				if !bytes.Equal(got.Pix, want.Pix) || got.Rect != want.Rect {
					t.Errorf("%s, %s, %d helpers, limit %dMB: not the pixels of one thread", iname, oname, c.helpers, c.limit>>20)
				}
				if used != 0 {
					t.Errorf("%s, %s, %d helpers: %d bytes still reserved", iname, oname, c.helpers, used)
				}
			}
		}
	}
	if n := tempFiles(dir); n != 0 {
		t.Errorf("%d temporary files left", n)
	}

	// Through the public setting: the same file with 1 and with 8 threads.
	in := images["photo 700x300"]
	var first []byte
	for _, threads := range []int{1, 4, 8} {
		out, err := FromBytes(in).Blur(2).Sharpen(SharpenOptions{Sigma: 1}).Modulate(1, 1.2, 10).Rotate(5, RotateOptions{Background: color.White}).
			Threads(threads).PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = out
		} else if !bytes.Equal(out, first) {
			t.Errorf("%d threads: a different file than with 1", threads)
		}
	}
	_ = fmt.Sprint
}

// closing counts the times it is closed.
type closing struct {
	pipeline.Source
	closed *int
}

func (c closing) Close() error { *c.closed++; return c.Source.Close() }

// TestReadOnce: once an encoder has read the last strip, the stages before
// it are closed, once, and their cores are its helpers; what they said of
// the image is still known.
func TestReadOnce(t *testing.T) {
	m := testutil.Natural(200, 100, 1)
	closed, all := 0, 0
	withFormats(t, Codec{Format: Format{Name: "reads", Extensions: []string{".reads"}},
		Encode: func(w io.Writer, src pipeline.Source, _ EncodeOptions) error {
			env, before := pipeline.EnvOf(src), pipeline.EnvOf(src).Helpers()
			b, model, opaque := src.Bounds(), src.ColorModel(), pipeline.IsOpaque(src)
			for {
				_, err := src.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					return err
				}
				if closed != 0 || env.Helpers() != before {
					t.Errorf("before the end: closed %d times, %d helpers, %d at the start", closed, env.Helpers(), before)
				}
			}
			if want := all - 1; closed != 1 || env.Helpers() != want {
				t.Errorf("%d threads: closed %d times, %d helpers, want %d", all, closed, env.Helpers(), want)
			}
			if _, err := src.Next(); err != io.EOF {
				t.Errorf("after the end: %v", err)
			}
			if src.Bounds() != b || src.ColorModel() != model || pipeline.IsOpaque(src) != opaque || pipeline.EnvOf(src) != env {
				t.Error("after the end it says something else of the image")
			}
			return nil
		}})
	for n := 1; n <= 5; n++ {
		closed, all = 0, min(n, runtime.NumCPU())
		src := FromSource(func(env *pipeline.Env) (pipeline.Source, error) {
			return closing{testutil.ChoppedEnv(m, 7, env), &closed}, nil
		})
		if err := src.ToFormat("reads").Threads(n).ToWriter(io.Discard); err != nil {
			t.Fatal(err)
		}
		if closed != 1 {
			t.Errorf("%d threads: closed %d times in all", n, closed)
		}
	}
}

// reusing hands out the rows of m, which is opaque, in one buffer, which it
// overwrites when it is closed, as one that gives its memory back may.
type reusing struct {
	m    *image.NRGBA
	env  *pipeline.Env
	n, y int
	buf  *image.NRGBA
}

func (s *reusing) Bounds() image.Rectangle { return s.m.Rect }
func (s *reusing) ColorModel() color.Model { return s.m.ColorModel() }
func (s *reusing) Env() *pipeline.Env      { return s.env }
func (s *reusing) Opaque() bool            { return true }

func (s *reusing) spoil() {
	if s.buf != nil {
		for i := range s.buf.Pix {
			s.buf.Pix[i] = 0x55
		}
	}
}

func (s *reusing) Close() error { s.spoil(); return nil }

func (s *reusing) Next() (image.Image, error) {
	s.spoil()
	if s.y == s.m.Rect.Max.Y {
		return nil, io.EOF
	}
	r := image.Rect(0, s.y, s.m.Rect.Max.X, min(s.y+s.n, s.m.Rect.Max.Y))
	if s.buf == nil {
		s.buf = image.NewNRGBA(image.Rect(0, 0, r.Dx(), s.n))
	}
	copy(s.buf.Pix, s.m.Pix[s.m.PixOffset(0, r.Min.Y):s.m.PixOffset(0, r.Max.Y-1)+4*r.Dx()])
	s.y = r.Max.Y
	return &image.NRGBA{Pix: s.buf.Pix[:r.Dy()*s.buf.Stride], Stride: s.buf.Stride, Rect: r}, nil
}

// TestStripLifetime: no encoder looks at a strip after the call that ends
// its life, the Next that finds the end or the Close, of a source of the
// caller's that uses its memory again.
func TestStripLifetime(t *testing.T) {
	m := testutil.Natural(301, 203, 5)
	for i := 3; i < len(m.Pix); i += 4 {
		m.Pix[i] = 255
	}
	outs := map[string]func(*Image) *Image{
		"jpeg":        func(i *Image) *Image { return i.JPEG() },
		"progressive": func(i *Image) *Image { return i.JPEG(JPEGOptions{Progressive: true, Trellis: true}) },
		"png":         func(i *Image) *Image { return i.PNG() },
		"palette":     func(i *Image) *Image { return i.PNG(PNGOptions{Colors: 64}) },
		"webp":        func(i *Image) *Image { return i.WebP() },
		"lossless":    func(i *Image) *Image { return i.WebP(WebPOptions{Lossless: true}) },
	}
	for _, f := range []string{"gif", "tiff", "bmp", "ico", "icns", "qoi", "pnm", "tga", "pdf"} {
		outs[f] = func(i *Image) *Image { return i.ToFormat(f) }
	}
	for name, out := range outs {
		// (An ICO is at most 256 wide.)
		run := func(i *Image) *Image {
			if name == "ico" || name == "icns" {
				i = i.Crop(0, 0, 200, 200)
			}
			return out(i)
		}
		want, err := run(FromImage(m)).ToBytes()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, n := range []int{7, 16, 203} {
			for threads := 1; threads <= 4; threads++ {
				got, err := run(FromSource(func(env *pipeline.Env) (pipeline.Source, error) {
					return &reusing{m: m, env: env, n: n}, nil
				})).Threads(threads).ToBytes()
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s in strips of %d on %d threads: other bytes than from the image (%v)", name, n, threads, err)
				}
			}
		}
	}
}

// TestHelpersMidway: helpers that are added while a grey image is resized
// find no fewer rows to work in than there are of them, nor do many.
func TestHelpersMidway(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 600, 600))
	for i := range m.Pix {
		m.Pix[i] = uint8(i*7 + i/600*3)
	}
	for _, method := range []Method{MethodLibvips, MethodPillow} {
		read := func(before, added int) *image.Gray {
			env := pipeline.NewEnv(0, "")
			env.SetHelpers(before)
			src, err := FromImage(m).Resize(300, 300, ResizeOptions{Method: method}).Stream(env)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			out := image.NewGray(image.Rect(0, 0, 300, 300))
			for {
				strip, err := src.Next()
				if err == io.EOF {
					return out
				}
				if err != nil {
					t.Fatal(err)
				}
				pipeline.CopyRows(out, strip, strip.Bounds().Min.Y, strip.Bounds().Max.Y)
				env.AddHelpers(added)
				added = 0
			}
		}
		want := read(0, 0)
		for _, c := range [][2]int{{0, 1}, {1, 5}, {16, 0}, {20, 3}} {
			if got := read(c[0], c[1]); !bytes.Equal(got.Pix, want.Pix) {
				t.Errorf("method %v with %d helpers and %d more: other pixels", method, c[0], c[1])
			}
		}
	}
}

// TestNothingReserved: an encoder leaves nothing reserved of the memory
// limit, also of an image that may be transparent.
func TestNothingReserved(t *testing.T) {
	m := testutil.Natural(300, 200, 5)
	for _, f := range []string{"jpeg", "pnm", "png", "webp", "gif", "tiff"} {
		var env *pipeline.Env
		src := FromSource(func(e *pipeline.Env) (pipeline.Source, error) {
			env = e
			return testutil.ChoppedEnv(m, 7, e), nil
		})
		if err := src.ToFormat(f).ToWriter(io.Discard); err != nil {
			t.Fatal(err)
		}
		if used := env.Budget.Used(); used != 0 {
			t.Errorf("%s: %d bytes left reserved", f, used)
		}
	}
}
