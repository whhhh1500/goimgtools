package ops

import (
	"image"
	"image/color"
	"io"
	"math/rand"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestOrientPlanes: a 4:2:0 image with even sides is turned as it is, and
// each of its three planes comes out as that plane turned on its own as a
// grey image, in every orientation that stores the image (all but a
// left-right mirror alone) and whatever the strips.
func TestOrientPlanes(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	collect := func(src pipeline.Source) image.Image {
		t.Helper()
		b := src.Bounds()
		var out image.Image
		for {
			s, err := src.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if out == nil {
				out = pipeline.NewBand(s, b)
			}
			pipeline.CopyRows(out, s, s.Bounds().Min.Y, s.Bounds().Max.Y)
		}
		src.Close()
		return out
	}
	plane := func(pix []uint8, stride, w, h int) *image.Gray {
		g := image.NewGray(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			copy(g.Pix[y*g.Stride:], pix[y*stride:][:w])
		}
		return g
	}
	for _, size := range [][2]int{{2, 2}, {2, 6}, {8, 2}, {34, 18}, {64, 50}, {130, 258}} {
		w, h := size[0], size[1]
		m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
		rng.Read(m.Y)
		rng.Read(m.Cb)
		rng.Read(m.Cr)
		for _, o := range []Orientation{Flip, Rotate90, Rotate180, Rotate270, {Swap: true}, {Swap: true, MirrorX: true, MirrorY: true}} {
			for _, rows := range []int{1, 2, 3, 7, 16, 64} {
				env := pipeline.NewEnv(0, t.TempDir())
				got, ok := collect(Orient(testutil.ChoppedEnv(m, rows, env), o)).(*image.YCbCr)
				if !ok {
					t.Fatalf("%v %+v: the result is not YCbCr", size, o)
				}
				if used := env.Budget.Used(); used != 0 {
					t.Errorf("%v %+v: %d bytes still reserved", size, o, used)
				}
				dw, dh := o.Size(w, h)
				if got.Rect != image.Rect(0, 0, dw, dh) || got.SubsampleRatio != image.YCbCrSubsampleRatio420 {
					t.Fatalf("%v %+v: result %v %v", size, o, got.Rect, got.SubsampleRatio)
				}
				for name, pl := range map[string][2]*image.Gray{
					"Y":  {plane(m.Y, m.YStride, w, h), plane(got.Y, got.YStride, dw, dh)},
					"Cb": {plane(m.Cb, m.CStride, w/2, h/2), plane(got.Cb, got.CStride, dw/2, dh/2)},
					"Cr": {plane(m.Cr, m.CStride, w/2, h/2), plane(got.Cr, got.CStride, dw/2, dh/2)},
				} {
					want := collect(Orient(testutil.ChoppedEnv(pl[0], 7, pipeline.NewEnv(0, t.TempDir())), o)).(*image.Gray)
					for i := range want.Pix {
						if want.Pix[i] != pl[1].Pix[i] {
							t.Fatalf("%v %+v, strips of %d rows: plane %s differs at %d", size, o, rows, name, i)
						}
					}
				}
			}
		}
	}
	// Odd sides, other subsampling, and an origin below zero (where a
	// chroma sample is not that of a 2×2 block): as before, through RGBA.
	for _, m := range []*image.YCbCr{
		image.NewYCbCr(image.Rect(0, 0, 33, 18), image.YCbCrSubsampleRatio420),
		image.NewYCbCr(image.Rect(0, 0, 34, 18), image.YCbCrSubsampleRatio422),
		image.NewYCbCr(image.Rect(-4, -6, 30, 12), image.YCbCrSubsampleRatio420),
	} {
		rng.Read(m.Y)
		if _, ok := collect(Orient(testutil.ChoppedEnv(m, 16, pipeline.NewEnv(0, t.TempDir())), Rotate90)).(*image.YCbCr); ok {
			t.Errorf("%v %v turned as YCbCr", m.Rect, m.SubsampleRatio)
		}
	}
}

// noStrips is a source that ends before its first strip.
type noStrips struct {
	env *pipeline.Env
	m   color.Model
}

func (e *noStrips) Env() *pipeline.Env         { return e.env }
func (e *noStrips) Bounds() image.Rectangle    { return image.Rect(0, 0, 8, 6) }
func (e *noStrips) ColorModel() color.Model    { return e.m }
func (e *noStrips) Close() error               { return nil }
func (e *noStrips) Next() (image.Image, error) { return nil, io.EOF }

// TestOrientNoStrips: an image that ends before its first strip is an error
// in every orientation, the same one each time it is asked for, with
// nothing left reserved.
func TestOrientNoStrips(t *testing.T) {
	for _, o := range []Orientation{Flop, Flip, Rotate90, Rotate180, Rotate270, {Swap: true}, {Swap: true, MirrorX: true, MirrorY: true}} {
		for _, m := range []color.Model{color.YCbCrModel, color.RGBAModel, color.GrayModel} {
			env := pipeline.NewEnv(0, t.TempDir())
			s := Orient(&noStrips{env: env, m: m}, o)
			_, err := s.Next()
			_, again := s.Next()
			if err != io.ErrUnexpectedEOF || again != io.ErrUnexpectedEOF {
				t.Errorf("%+v: %v, then %v", o, err, again)
			}
			s.Close()
			if used := env.Budget.Used(); used != 0 {
				t.Errorf("%+v: %d bytes still reserved", o, used)
			}
		}
	}
}
