package tests

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"io"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestReadTwice: the operations that have to see the whole image first
// (Trim, Normalize, AutoContrast, Equalize, Enhance) read an image that
// comes from bytes twice instead of keeping a copy of it; the result is
// that of the same image from a plain reader, which is copied, on one
// thread and on four, and also when another operation comes first.
func TestReadTwice(t *testing.T) {
	// A picture with a plain border, a gradient and some texture.
	const w, h = 700, 500
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA{250, 250, 250, 255}
			if x > 40 && x < w-60 && y > 30 && y < h-50 {
				n := uint8((x*5 ^ y*3) & 31)
				c = color.NRGBA{uint8(40 + x*150/w + int(n)), uint8(60 + y*120/h), uint8(90 + int(n)), 255}
			}
			m.SetNRGBA(x, y, c)
		}
	}
	inputs := map[string][]byte{
		"jpeg": jpegBytes(m, 92),
		"png":  must(FromImage(m).PNG().ToBytes()),
		"webp": must(FromImage(m).WebP(WebPOptions{Lossless: true}).ToBytes()),
		"gif":  must(FromImage(m).GIF().ToBytes()),
		"tiff": must(FromImage(m).TIFF().ToBytes()),
		"bmp":  must(FromImage(m).BMP().ToBytes()),
	}
	steps := map[string]func(*Image) *Image{
		"trim":          func(m *Image) *Image { return m.Trim(20) },
		"normalize":     func(m *Image) *Image { return m.Normalize() },
		"auto contrast": func(m *Image) *Image { return m.AutoContrast() },
		"equalize":      func(m *Image) *Image { return m.Equalize() },
		"contrast":      func(m *Image) *Image { return m.Enhance(EnhanceContrast, 1.5) },
		"trim, resize":  func(m *Image) *Image { return m.Trim(20).Resize(200, 0) },
		"flop, trim":    func(m *Image) *Image { return m.Flop().Trim(20) },
		"trim twice":    func(m *Image) *Image { return m.Trim(20).Trim(1) },
	}
	for format, in := range inputs {
		for name, step := range steps {
			// A reader that is only a reader: copied to working storage.
			want, err := step(FromReader(struct{ io.Reader }{bytes.NewReader(in)})).PNG(PNGOptions{CompressionLevel: 1}).ToBytes()
			if err != nil {
				t.Fatalf("%s, %s from a reader: %v", format, name, err)
			}
			for _, threads := range []int{1, 4} {
				got, err := step(FromBytes(in).Threads(threads)).PNG(PNGOptions{CompressionLevel: 1}).ToBytes()
				if err != nil {
					t.Fatalf("%s, %s on %d threads: %v", format, name, threads, err)
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s, %s on %d threads: not the picture the copied image gives", format, name, threads)
				}
			}
		}
	}
	// A decoder that was told to scale the image while decoding it (a WebP
	// for sharp's resize) is not asked for the image again: it would come
	// at its full size. With a hook around the steps nothing is read twice,
	// which gives the picture to hold it against.
	pass := func(_ Step, in pipeline.Source, run func(pipeline.Source) (pipeline.Source, error)) (pipeline.Source, error) {
		return run(in)
	}
	lossy := must(FromImage(m).WebP(WebPOptions{Quality: 90}).ToBytes())
	for name, step := range map[string]func(*Image) *Image{
		"trim":      func(m *Image) *Image { return m.Trim(20) },
		"normalize": func(m *Image) *Image { return m.Normalize() },
	} {
		for _, o := range []ResizeOptions{
			{Method: MethodLibvips, FastShrinkOnLoad: true},
			{Method: MethodLibvips},
			{FastShrinkOnLoad: true},
			{},
		} {
			for _, in := range [][]byte{lossy, inputs["jpeg"]} {
				got, err := step(FromBytes(in).Resize(w/2, h/2, o)).PNG(PNGOptions{CompressionLevel: 1}).ToBytes()
				if err != nil {
					t.Fatalf("resize %+v, %s: %v", o, name, err)
				}
				want := must(step(FromBytes(in).Around(pass).Resize(w/2, h/2, o)).PNG(PNGOptions{CompressionLevel: 1}).ToBytes())
				if !bytes.Equal(got, want) {
					t.Errorf("resize %+v, %s: not the picture made step by step", o, name)
				}
			}
		}
	}
	// A context of a type that cannot be compared is no trouble.
	type tagged struct {
		context.Context
		tags map[string]int
	}
	if _, err := FromBytes(inputs["jpeg"]).WithContext(tagged{context.Background(), nil}).Trim(20).PNG().ToBytes(); err != nil {
		t.Errorf("with a context that cannot be compared: %v", err)
	}
	// A damaged file fails the same way, and leaves nothing behind.
	cut := inputs["png"][:len(inputs["png"])*2/3]
	dir := t.TempDir()
	if _, err := FromBytes(cut).TempDir(dir).Trim(20).PNG().ToBytes(); err == nil {
		t.Error("a truncated PNG was trimmed without an error")
	}
	if left := tempFiles(dir); left > 0 {
		t.Errorf("%d temporary files left", left)
	}
}
