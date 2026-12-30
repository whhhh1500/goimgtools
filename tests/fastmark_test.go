package tests

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"runtime"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/inspect"
	"github.com/whhhh1500/goimgtools/internal/testutil"
)

func fastMark(key string) InvisibleWatermarkOptions {
	return InvisibleWatermarkOptions{Key: key, Kind: WatermarkFast}
}

func readFastMark(t *testing.T, m *Image, key string) string {
	t.Helper()
	got, ok, err := inspect.ReadWatermarkFast(m, key)
	if err != nil {
		t.Fatal(err)
	}
	if ok != (got != nil) {
		t.Fatalf("read %q, found %v", got, ok)
	}
	return string(got)
}

// TestFastWatermark: a mark of WatermarkFast is read back by
// ReadWatermarkFast with its key after compression and crops, whatever the
// picture's width and height, by ReadWatermark too, and not with another
// key; nothing is read from the picture unmarked.
func TestFastWatermark(t *testing.T) {
	src := testutil.Natural(800, 600, 3)
	marked := must(FromImage(src).InvisibleWatermark([]byte("user-1234"), fastMark("k")).PNG().ToBytes())
	for name, m := range map[string]*Image{
		"as it is":       FromBytes(marked).PNG(),
		"jpeg 60":        FromBytes(marked).JPEG(JPEGOptions{Quality: 60}),
		"webp 90":        FromBytes(marked).WebP(WebPOptions{Quality: 90}),
		"cropped":        FromBytes(marked).Crop(151, 87, 300, 300).JPEG(JPEGOptions{Quality: 85}),
		"narrow":         FromBytes(marked).Crop(333, 1, 131, 599).JPEG(JPEGOptions{Quality: 85}),
		"low":            FromBytes(marked).Crop(3, 201, 797, 130).JPEG(JPEGOptions{Quality: 85}),
		"darker":         FromBytes(marked).Linear(0.8, 10).JPEG(JPEGOptions{Quality: 85}),
		"grey":           FromBytes(marked).Grayscale().JPEG(JPEGOptions{Quality: 75}),
		"palette":        FromBytes(marked).GIF(),
		"just two tiles": FromBytes(marked).Crop(40, 30, 256, 256).PNG(),
	} {
		out := must(m.ToBytes())
		if got := readFastMark(t, FromBytes(out), "k"); got != "user-1234" {
			t.Errorf("%s: read %q", name, got)
		}
		if got := readFastMark(t, FromBytes(out), "other"); got != "" {
			t.Errorf("%s: read %q with another key", name, got)
		}
	}
	if got := readFastMark(t, FromImage(src), "k"); got != "" {
		t.Errorf("read %q from the picture unmarked", got)
	}
	if got, ok := readMark(t, marked, "k"); !ok || string(got) != "user-1234" {
		t.Errorf("ReadWatermark read %q, %v", got, ok)
	}
	// The operations run first; the image is left as it was.
	m := FromBytes(marked).Crop(100, 100, 400, 400)
	for range 2 {
		if got := readFastMark(t, m, "k"); got != "user-1234" {
			t.Errorf("cropped by its operations: read %q", got)
		}
	}
	// The kinds of pixels a source may hand out.
	rgba := image.NewRGBA(image.Rect(-3, 5, 797, 605))
	deep := image.NewNRGBA64(image.Rect(0, 0, 800, 600))
	half := image.NewRGBA(rgba.Rect)
	for y := range 600 {
		for x := range 800 {
			c := src.NRGBAAt(x, y)
			rgba.Set(x-3, y+5, c)
			deep.Set(x, y, c)
			c.A = 200
			half.Set(x-3, y+5, c)
		}
	}
	for name, p := range map[string]image.Image{"RGBA": rgba, "16 bits": deep, "half transparent": half} {
		out := must(FromImage(p).InvisibleWatermark([]byte{0}, fastMark("")).PNG().ToBytes())
		if got := readFastMark(t, FromBytes(out), ""); got != "\x00" {
			t.Errorf("%s: read %q", name, got)
		}
		b, err := FromBytes(out).ToImage()
		if err != nil {
			t.Fatal(err)
		}
		if got := readFastMark(t, FromImage(b), ""); got != "\x00" {
			t.Errorf("%s, as an image: read %q", name, got)
		}
	}
	// Nothing to find, and no trouble.
	flat := image.NewNRGBA(image.Rect(0, 0, 300, 270))
	for _, p := range []image.Image{image.NewGray(image.Rect(0, 0, 1, 1)), image.NewGray(image.Rect(0, 0, 32, 32)), image.NewGray(image.Rect(0, 0, 33, 700)), flat} {
		if got := readFastMark(t, FromImage(p), "k"); got != "" {
			t.Errorf("read %q from a blank picture", got)
		}
	}
	if _, _, err := inspect.ReadWatermarkFast(nil, ""); err == nil {
		t.Error("ReadWatermarkFast(nil): no error")
	}
	if _, _, err := inspect.ReadWatermarkFast(FromBytes([]byte("no picture")), ""); err == nil {
		t.Error("not an image: no error")
	}
	if _, _, err := inspect.ReadWatermarkFast(FromBytes(marked).MemoryLimit(1<<20), "k"); !errors.Is(err, ErrMemoryLimit) {
		t.Errorf("a limit of 1MB: %v", err)
	}
}

// TestFastWatermarkLarge: ReadWatermark, which reduces a large picture
// first, finds a fast mark in it as well.
func TestFastWatermarkLarge(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("takes long under emulation")
	}
	marked := must(FromImage(testutil.Natural(2600, 2200, 4)).InvisibleWatermark([]byte("large"), fastMark("k")).JPEG(JPEGOptions{Quality: 85}).ToBytes())
	if got := readFastMark(t, FromBytes(marked), "k"); got != "large" {
		t.Errorf("ReadWatermarkFast read %q", got)
	}
	if got, ok, err := inspect.ReadWatermark(FromBytes(marked).Threads(4), "k"); err != nil || !ok || string(got) != "large" {
		t.Errorf("ReadWatermark read %q, %v, %v", got, ok, err)
	}
}

// TestFastWatermarkSame: the marked picture is the same however many
// threads make it, whatever the memory limit and the source's strips, and
// by name; transparency is kept, and a grey picture stays grey.
func TestFastWatermarkSame(t *testing.T) {
	src := testutil.Natural(2100, 90, 5)
	for i := 3; i < len(src.Pix); i += 4 {
		src.Pix[i] = uint8(i / 4 % 256)
	}
	in := pngBytes(t, src)
	o := InvisibleWatermarkOptions{Key: "k", Kind: WatermarkFast, Strength: 1.5}
	pixels := func(m *Image) []uint8 {
		p, err := m.ToImage()
		if err != nil {
			t.Fatal(err)
		}
		n := image.NewNRGBA(p.Bounds())
		for y := range 90 {
			for x := range 2100 {
				n.Set(x, y, p.At(x, y))
			}
		}
		return n.Pix
	}
	want := pixels(FromBytes(in).InvisibleWatermark([]byte("x"), o))
	for i, m := range []*Image{
		FromBytes(in).Threads(4).InvisibleWatermark([]byte("x"), o),
		FromBytes(in).MemoryLimit(5<<20).InvisibleWatermark([]byte("x"), o),
		FromImage(src).Threads(3).InvisibleWatermark([]byte("x"), o),
		FromBytes(in).Do("invisible-watermark", "x", "k", "fast", "1.5"),
	} {
		if !bytes.Equal(pixels(m), want) {
			t.Errorf("%d: another picture", i)
		}
	}
	changed := 0
	for i := range want {
		if d := int(want[i]) - int(src.Pix[i]); i%4 == 3 && d != 0 {
			t.Fatalf("alpha changed at %d", i/4)
		} else if d != 0 {
			changed++
		}
	}
	if changed < len(want)/4 {
		t.Errorf("only %d of %d values changed", changed, len(want))
	}
	g := image.NewGray(image.Rect(0, 0, 300, 200))
	for i := range g.Pix {
		g.Pix[i] = uint8(i * 7 % 251)
	}
	grey := decodePNG(t, must(FromImage(g).InvisibleWatermark([]byte("x"), o).PNG().ToBytes()))
	if grey.ColorModel() != color.GrayModel {
		t.Errorf("a grey picture came out as %T", grey)
	}
	if _, err := FromBytes(in).InvisibleWatermark([]byte("x"), InvisibleWatermarkOptions{Kind: WatermarkFast, Density: 4}).PNG().ToBytes(); err == nil {
		t.Error("a density: no error")
	}
}
