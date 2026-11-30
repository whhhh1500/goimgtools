package tests

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"testing"

	. "github.com/whhhh1500/goimgtools"
)

// TestTrellisBlackAndWhite: with Trellis the differences of the DC values
// of a black block and a white one have a code at the highest qualities
// too, where the steps are 1 (they failed from quality 96), and the image
// comes out as without it; so does MinSSIM, which begins at quality 100.
func TestTrellisBlackAndWhite(t *testing.T) {
	grey := image.NewGray(image.Rect(0, 0, 256, 64))
	colour := image.NewRGBA(grey.Rect)
	for y := 0; y < 64; y++ {
		for x := 0; x < 256; x++ {
			v := uint8(0)
			if (x/16+y/16)%2 == 1 {
				v = 255
			}
			grey.SetGray(x, y, color.Gray{v})
			colour.SetRGBA(x, y, color.RGBA{v, v, v, 255})
		}
	}
	check := func(what string, m image.Image, b []byte, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", what, err)
			return
		}
		got, err := FromBytes(b).ToImage()
		if err != nil {
			t.Fatal(err)
		}
		for y := 0; y < 64; y++ {
			for x := 0; x < 256; x++ {
				g, _, _, _ := got.At(x, y).RGBA()
				w, _, _, _ := m.At(x, y).RGBA()
				if d := int(g>>8) - int(w>>8); d < -4 || d > 4 {
					t.Fatalf("%s: pixel (%d,%d) is %d, want %d", what, x, y, g>>8, w>>8)
				}
			}
		}
	}
	for name, m := range map[string]image.Image{"grey": grey, "colour": colour} {
		for _, o := range []JPEGOptions{{}, {Optimize: true}, {Progressive: true}, {OvershootDeringing: true}, {ChromaSubsampling: Chroma444}} {
			o.Trellis = true
			for o.Quality = 95; o.Quality <= 100; o.Quality++ {
				b, err := FromImage(m).JPEG(o).ToBytes()
				check(name, m, b, err)
			}
		}
		b, err := FromImage(m).MinSSIM(0.98).JPEG(JPEGOptions{Trellis: true}).ToBytes()
		check(name+", MinSSIM", m, b, err)
	}
}

// TestYCbCrKept: a JPEG goes into a JPEG or a lossy WebP without its chroma
// being brought to full size and back when the operations leave it as it
// is, also when they are turns that do not turn it; not when they do, nor
// when its colours are converted, by ToProfile alone too, nor into finer
// chroma or a near-lossless WebP, where its chroma would be repeated rather
// than interpolated.
func TestYCbCrKept(t *testing.T) {
	jpg, err := FromBytes(sourcePNG(t, "pillow/source.png")).JPEG(JPEGOptions{Quality: 90}).ToBytes()
	if err != nil {
		t.Fatal(err)
	}
	oriented := func(o int) []byte {
		exif := append([]byte("Exif\x00\x00"), exifWithOrientation(binary.LittleEndian, o)...)
		seg := append([]byte{0xff, 0xe1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}, exif...)
		return withAPP(jpg, seg)
	}
	get := func(m *Image) []byte {
		t.Helper()
		b, e := m.ToBytes()
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	for name, set := range map[string]func(m *Image) *Image{
		"jpeg": func(m *Image) *Image { return m.JPEG(JPEGOptions{Quality: 80}) },
		"webp": func(m *Image) *Image { return m.WebP(WebPOptions{Quality: 80}) },
	} {
		for _, threads := range []int{1, 4} {
			want := get(set(FromBytes(jpg).Threads(threads)))
			for what, m := range map[string]*Image{
				"AutoOrient, no orientation":  FromBytes(jpg).AutoOrient(),
				"AutoOrient, orientation 1":   FromBytes(oriented(1)).AutoOrient(),
				"Rotate(0)":                   FromBytes(jpg).Rotate(0),
				"Rotate(360) and AutoOrient":  FromBytes(jpg).Rotate(360).AutoOrient(),
				"a plain copy, orientation 6": FromBytes(oriented(6)),
			} {
				if !bytes.Equal(get(set(m.Threads(threads))), want) {
					t.Errorf("%s, %s, %d threads: not the file without an operation", name, what, threads)
				}
			}
			turned := get(set(FromBytes(oriented(6)).AutoOrient().Threads(threads)))
			if !bytes.Equal(turned, get(set(FromBytes(jpg).Rotate(90).Threads(threads)))) {
				t.Errorf("%s, %d threads: AutoOrient with orientation 6 is not Rotate(90)", name, threads)
			}
			if bytes.Equal(turned, want) {
				t.Errorf("%s: not turned", name)
			}
		}
	}

	// Finer chroma than the file's: what the decoded image gives.
	for _, in := range []ChromaSubsampling{Chroma420, Chroma422, Chroma444} {
		jpg := get(FromBytes(jpg).JPEG(JPEGOptions{Quality: 90, ChromaSubsampling: in}))
		decoded := get(FromBytes(jpg).PNG())
		for out := in + 1; out <= Chroma444; out++ {
			o := JPEGOptions{Quality: 95, ChromaSubsampling: out}
			want := get(FromBytes(decoded).JPEG(o))
			if !bytes.Equal(get(FromBytes(jpg).JPEG(o)), want) || !bytes.Equal(get(FromBytes(jpg).AutoOrient().JPEG(o)), want) {
				t.Errorf("chroma %d to %d: not the JPEG of the decoded image", in, out)
			}
		}
		// A near-lossless WebP of quality 100 is lossless.
		pixels, err := FromBytes(jpg).ToImage()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range []*Image{FromBytes(jpg), FromBytes(jpg).AutoOrient()} {
			got, err := FromBytes(get(m.WebP(WebPOptions{NearLossless: true, Quality: 100}))).ToImage()
			if err != nil {
				t.Fatal(err)
			}
			sameImage(t, "near-lossless at quality 100", got, pixels)
		}
		// With a turn, a lossy WebP from finer chroma than its own is that
		// of the decoded image.
		if in != Chroma420 && !bytes.Equal(get(FromBytes(jpg).Rotate(0).WebP()), get(FromBytes(decoded).WebP())) {
			t.Errorf("chroma %d to a WebP with Rotate(0): not the WebP of the decoded image", in)
		}
	}

	// The pixels converted are those of the image, whatever they go into.
	for _, p := range [][]byte{ProfileDisplayP3(), ProfileAdobeRGB()} {
		o := JPEGOptions{Quality: 100, ChromaSubsampling: Chroma444}
		png := get(FromBytes(jpg).ToProfile(p).PNG())
		if !bytes.Equal(get(FromBytes(jpg).ToProfile(p).JPEG(o)), get(FromBytes(png).JPEG(o))) {
			t.Error("ToProfile into a JPEG is not the same as by way of a PNG")
		}
	}
}
