package tests

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"os"
	"path/filepath"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// faintFrame is a picture in a frame that Trim(10) takes off: a bright
// subject on grey, and around it stripes of shades so close to the grey
// that they go too, unless an operation before it parts them.
func faintFrame() *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, 160, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 160; x++ {
			c := color.NRGBA{124, 124, 124, 255}
			switch {
			case x >= 60 && x < 100 && y >= 45 && y < 80:
				c = color.NRGBA{uint8(150 + x), uint8(2 * y), 30, 255}
			case x >= 20 && x < 140 && y >= 15 && y < 105:
				c = color.NRGBA{130, 124, 118, 255}
			case x >= 10 && x < 150 && y >= 8 && y < 112:
				c = color.NRGBA{124, 130, 127, 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// autoCrop is an operation of the caller's whose size depends on the
// pixels, as Trim's does: what is left of the rows above the first whose
// first pixel is dark.
type autoCrop struct{}

func (autoCrop) Apply(src pipeline.Source) (pipeline.Source, error) {
	rec, err := pipeline.Record(src)
	if err != nil {
		return nil, err
	}
	defer rec.Close()
	in, err := rec.Source()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	b := src.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	n := 0
	for {
		s, err := in.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		for y := s.Bounds().Min.Y; y < s.Bounds().Max.Y; y++ {
			if r, _, _, _ := s.At(b.Min.X+b.Dx()/2, y).RGBA(); r>>8 < 100 && n == 0 {
				n = y - b.Min.Y
			}
			for x := 0; x < b.Dx(); x++ {
				out.Set(x, y-b.Min.Y, s.At(b.Min.X+x, y))
			}
		}
	}
	env := pipeline.EnvOf(src)
	if err := src.Close(); err != nil {
		return nil, err
	}
	return pipeline.FromImage(out.SubImage(image.Rect(0, 0, b.Dx(), max(1, n))), env), nil
}

// TestOutputSizeBeforeTrim: OutputSize is the size of what comes out, also
// when the operations before a Trim, or before an operation of the
// caller's, decide what it crops; and Join, which asks for it, lays such
// images out.
func TestOutputSizeBeforeTrim(t *testing.T) {
	logo := testutil.Images(30, 20)["rgba-opaque"]
	mask := image.NewGray(image.Rect(0, 0, 160, 120))
	for i := range mask.Pix {
		mask.Pix[i] = uint8(i % 160)
	}
	lut, err := NewLUT3D(17, func(r, g, b float64) (float64, float64, float64) { return 1 - r, g * g, b })
	if err != nil {
		t.Fatal(err)
	}
	steps := map[string]func(*Image) *Image{
		"nothing":      func(m *Image) *Image { return m },
		"blur":         func(m *Image) *Image { return m.Blur(6) },
		"box blur":     func(m *Image) *Image { return m.BoxBlur(7) },
		"sharpen":      func(m *Image) *Image { return m.Sharpen(SharpenOptions{Sigma: 3, Amount: 5}) },
		"grayscale":    func(m *Image) *Image { return m.Grayscale() },
		"modulate":     func(m *Image) *Image { return m.Modulate(1.6, 3, 40) },
		"negate":       func(m *Image) *Image { return m.Negate() },
		"linear":       func(m *Image) *Image { return m.Linear(4, -380) },
		"gamma":        func(m *Image) *Image { return m.Gamma(2.2) },
		"threshold":    func(m *Image) *Image { return m.Threshold(127) },
		"tint":         func(m *Image) *Image { return m.Tint(color.RGBA{200, 100, 0, 255}) },
		"normalize":    func(m *Image) *Image { return m.Normalize() },
		"clahe":        func(m *Image) *Image { return m.CLAHE(CLAHEOptions{Width: 17, Height: 12}) },
		"median":       func(m *Image) *Image { return m.Median(9) },
		"rank":         func(m *Image) *Image { return m.Rank(5, 3) },
		"dilate":       func(m *Image) *Image { return m.Dilate(5) },
		"erode":        func(m *Image) *Image { return m.Erode(5) },
		"posterize":    func(m *Image) *Image { return m.Posterize(1) },
		"solarize":     func(m *Image) *Image { return m.Solarize(126) },
		"equalize":     func(m *Image) *Image { return m.Equalize() },
		"autocontrast": func(m *Image) *Image { return m.AutoContrast(AutoContrastOptions{CutoffLow: 30, CutoffHigh: 10}) },
		"enhance":      func(m *Image) *Image { return m.Enhance(EnhanceContrast, 6) },
		"filter":       func(m *Image) *Image { return m.Filter(FilterEmboss) },
		"curves":       func(m *Image) *Image { return m.Curves([][2]uint8{{0, 0}, {120, 20}, {132, 230}, {255, 255}}) },
		"colour table": func(m *Image) *Image { return m.ColorLUT(lut) },
		"watermark":    func(m *Image) *Image { return m.InvisibleWatermark([]byte("ab")) },
		"flood fill":   func(m *Image) *Image { return m.FloodFill(30, 30, color.Black) },
		"draw":         func(m *Image) *Image { return m.Draw(Line(0, 0, 160, 118).Stroke(color.Black, 3)) },
		"recomb": func(m *Image) *Image {
			return m.Recomb([][]float64{{9, -8, 0}, {0, 1, 0}, {0, 0, 1}})
		},
		"convolve": func(m *Image) *Image {
			return m.Convolve(Convolution{Width: 3, Height: 3, Weights: []float64{1, 2, 1, 2, 4, 2, 1, 2, 1}})
		},
		"extract":       func(m *Image) *Image { return m.ExtractChannel(ChannelRed) },
		"remove alpha":  func(m *Image) *Image { return m.RemoveAlpha() },
		"ensure alpha":  func(m *Image) *Image { return m.EnsureAlpha(0.5) },
		"join channel":  func(m *Image) *Image { return m.JoinChannel(FromImage(mask)) },
		"boolean":       func(m *Image) *Image { return m.Boolean(FromImage(faintFrame()).Rotate(180).Blur(4), BoolEor) },
		"composite":     func(m *Image) *Image { return m.Composite(FromImage(logo)) },
		"flatten":       func(m *Image) *Image { return m.EnsureAlpha(0.5).Flatten(color.White) },
		"extend, edges": func(m *Image) *Image { return m.Linear(4, -380).Extend(9, 9, 9, 9, ExtendOptions{Mode: ExtendMirror}) },
		"resize": func(m *Image) *Image {
			return m.Linear(4, -380).Resize(100, 100, ResizeOptions{Fit: FitCover}).Blur(2)
		},
		"pixels": func(m *Image) *Image {
			return m.Linear(3, -260).Pixels(func(s *image.NRGBA) error { return nil })
		},
		"two trims": func(m *Image) *Image { return m.Blur(6).Trim(10).Linear(4, -380) },
	}
	trim, ok := LookupOperation("trim")
	if !ok {
		t.Fatal("no operation trim")
	}
	trims := map[string]func(*Image) *Image{
		"Trim": func(m *Image) *Image { return m.Trim(10) },
		"Do":   func(m *Image) *Image { return m.Do("trim", "10") },
		"Pipe of a made trim": func(m *Image) *Image {
			op, err := trim.New("10")
			if err != nil {
				t.Fatal(err)
			}
			return m.Pipe(op)
		},
		"an operation of the caller's": func(m *Image) *Image { return m.Pipe(autoCrop{}) },
		"Trim in the middle":           func(m *Image) *Image { return m.Trim(10).Negate().Blur(3).Extend(1, 2, 3, 4) },
		"Trim, hooks": func(m *Image) *Image {
			return m.Trim(10).Around(func(_ Step, in pipeline.Source, run func(pipeline.Source) (pipeline.Source, error)) (pipeline.Source, error) {
				return run(in)
			})
		},
	}
	check := func(what string, m func() *Image) bool {
		t.Helper()
		w, h, err := m().OutputSize()
		if err != nil {
			t.Errorf("%s: OutputSize: %v", what, err)
			return false
		}
		out, err := m().ToImage()
		if err != nil {
			t.Errorf("%s: %v", what, err)
			return false
		}
		if got := out.Bounds().Size(); got != image.Pt(w, h) {
			t.Errorf("%s: OutputSize %dx%d, the image %v", what, w, h, got)
			return false
		}
		return true
	}
	in := pngBytes(t, faintFrame())
	for tname, trim := range trims {
		for sname, step := range steps {
			check(sname+", "+tname, func() *Image { return trim(step(FromBytes(in))) })
		}
	}

	// The colours of a CMYK file are converted before anything else.
	files, err := filepath.Glob("testdata/icc/cmyk-*.jpg")
	if err != nil || len(files) == 0 {
		t.Fatal("no CMYK files", err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, threshold := range []float64{10, 80, 247, 249, 251, 253} {
			check(fmt.Sprintf("%s, Trim(%v)", filepath.Base(f), threshold), func() *Image { return FromBytes(data).Trim(threshold) })
		}
	}

	for name, step := range map[string]func(*Image) *Image{"blur": steps["blur"], "composite": steps["composite"]} {
		a := step(FromBytes(in)).Trim(10)
		w, h, err := a.Clone().OutputSize()
		if err != nil {
			t.Fatal(err)
		}
		out, err := Join([]*Image{a, a}).ToImage()
		if err != nil {
			t.Errorf("Join, %s before Trim: %v", name, err)
		} else if got := out.Bounds().Size(); got != image.Pt(2*w, h) {
			t.Errorf("Join, %s before Trim: %v, want two of %dx%d", name, got, w, h)
		}
	}
}

// TestOutputSizeLeavesReaders: asking for the size does not read another
// image that can be read only once (FromReader), before a Trim neither, so
// the recipe can still be run; nor, after the last Trim, any other.
func TestOutputSizeLeavesReaders(t *testing.T) {
	in := pngBytes(t, faintFrame())
	logo := pngBytes(t, testutil.Images(30, 20)["rgba-opaque"])
	once := func() *Image { return FromReader(bytes.NewReader(logo)) }
	for name, m := range map[string]*Image{
		"composite":        FromBytes(in).Composite(once(), CompositeOptions{Gravity: Center}).Trim(10),
		"composite, inner": FromBytes(in).Composite(FromBytes(logo).Composite(once()), CompositeOptions{Gravity: Center}).Trim(10),
		"composite after":  FromBytes(in).Trim(10).Composite(once()),
	} {
		w, h, err := m.OutputSize()
		if err != nil {
			t.Errorf("%s: OutputSize: %v", name, err)
			continue
		}
		out, err := m.ToImage()
		if err != nil {
			t.Errorf("%s: after OutputSize: %v", name, err)
		} else if got := out.Bounds().Size(); got != image.Pt(w, h) {
			t.Errorf("%s: OutputSize %dx%d, the image %v", name, w, h, got)
		}
	}
	broken := errors.New("broken")
	bad := FromSource(func(*pipeline.Env) (pipeline.Source, error) { return nil, broken })
	if _, _, err := FromBytes(in).Trim(10).Composite(bad).OutputSize(); err != nil {
		t.Errorf("an overlay after the Trim was opened: %v", err)
	}
	if _, _, err := FromBytes(in).Composite(bad).Trim(10).OutputSize(); !errors.Is(err, broken) {
		t.Errorf("an overlay before the Trim: %v", err)
	}
}
