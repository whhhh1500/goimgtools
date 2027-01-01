package tests

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	. "github.com/whhhh1500/goimgtools"
)

// TestShrinkOnLoadByDefault: without any option, a JPEG or a lossy WebP
// reduced to a quarter of its size or less is reduced by the decoder first,
// as far as leaves the resize a reduction of 2: the size of the result is
// the same as for the whole image decoded (FullDecode), the pixels are
// close to those, and closer than FastShrinkOnLoad's. A smaller reduction,
// KernelNearest, LinearLight and the methods of sharp and Pillow are as
// they were.
func TestShrinkOnLoadByDefault(t *testing.T) {
	// Smooth with some texture: what a photograph is to a resize.
	pic := func(w, h int) *image.RGBA {
		m := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				n := uint8((x*7 ^ y*13) & 15)
				m.SetRGBA(x, y, color.RGBA{uint8(x*240/w) + n, uint8(y*240/h) + n, uint8((x+y)*240/(w+h)) + n, 255})
			}
		}
		return m
	}
	pixels := func(m *Image) (image.Rectangle, []uint8) {
		img, err := m.ToImage()
		if err != nil {
			t.Fatal(err)
		}
		b := img.Bounds()
		out := make([]uint8, 0, 3*b.Dx()*b.Dy())
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, _ := img.At(x, y).RGBA()
				out = append(out, uint8(r>>8), uint8(g>>8), uint8(bl>>8))
			}
		}
		return b, out
	}
	mean := func(a, b []uint8) float64 {
		var sum int
		for i := range a {
			sum += max(int(a[i])-int(b[i]), int(b[i])-int(a[i]))
		}
		return float64(sum) / float64(len(a))
	}
	src := pic(1001, 667)
	inputs := map[string][]byte{
		"jpeg": jpegBytes(src, 90),
		"webp": must(FromImage(src).WebP(WebPOptions{Quality: 90}).ToBytes()),
	}
	for name, in := range inputs {
		for _, box := range []int{400, 260, 240, 120, 61, 20} {
			factor := 1001 / float64(box)
			fb, full := pixels(FromBytes(in).Resize(box, box, ResizeOptions{FullDecode: true}))
			db, def := pixels(FromBytes(in).Resize(box, box))
			_, fast := pixels(FromBytes(in).Resize(box, box, ResizeOptions{FastShrinkOnLoad: true}))
			if db != fb {
				t.Fatalf("%s box %d: size %v, %v of the whole image", name, box, db, fb)
			}
			d := mean(def, full)
			switch {
			case factor < 4:
				if !bytes.Equal(def, full) {
					t.Errorf("%s box %d (a reduction of %.1f): not the resize of the whole image", name, box, factor)
				}
			case d == 0:
				t.Errorf("%s box %d (a reduction of %.1f): the decoder did not reduce the image", name, box, factor)
			case d > 0.7:
				t.Errorf("%s box %d: %.2f levels from the resize of the whole image on average", name, box, d)
			case mean(fast, full) < d:
				t.Errorf("%s box %d: %.2f levels from the whole image, FastShrinkOnLoad %.2f", name, box, d, mean(fast, full))
			}
		}
		for what, o := range map[string]ResizeOptions{
			"nearest":      {Kernel: KernelNearest},
			"linear light": {LinearLight: true},
		} {
			with := o
			with.FullDecode = true
			_, a := pixels(FromBytes(in).Resize(61, 61, o))
			_, b := pixels(FromBytes(in).Resize(61, 61, with))
			if !bytes.Equal(a, b) {
				t.Errorf("%s, %s: the decoder reduced the image", name, what)
			}
		}
		// Not the first step: every pixel is needed for the one before.
		_, a := pixels(FromBytes(in).Negate().Resize(61, 61))
		_, b := pixels(FromBytes(in).Negate().Resize(61, 61, ResizeOptions{FullDecode: true}))
		if !bytes.Equal(a, b) {
			t.Errorf("%s: reduced by the decoder before another step", name)
		}
	}
}
