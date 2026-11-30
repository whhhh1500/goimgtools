package tests

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io"
	"runtime"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/inspect"
	"github.com/whhhh1500/goimgtools/internal/webpstream"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// metaAnimations are an APNG and a WebP of the same three frames, 96x64,
// with a Display P3 profile, an EXIF block of the orientation and an XMP
// packet.
func metaAnimations(t *testing.T, orient int) map[string][]byte {
	t.Helper()
	in := encodeAll(t, movingAnimation(96, 64, 3, false))
	exif := exifWithOrientation(binary.BigEndian, orient)
	xmp := []byte("<x:xmpmeta xmlns:x='adobe:ns:meta/'/>")

	// The chunks go after IHDR; the profile's is that of a still image.
	still, err := FromImage(image.NewNRGBA(image.Rect(0, 0, 1, 1))).ToProfile(ProfileDisplayP3()).PNG().ToBytes()
	if err != nil {
		t.Fatal(err)
	}
	var chunks []byte
	for pos := 8; pos+12 <= len(still); {
		n := 12 + int(binary.BigEndian.Uint32(still[pos:]))
		if string(still[pos+4:pos+8]) == "iCCP" {
			chunks = append(chunks, still[pos:pos+n]...)
		}
		pos += n
	}
	if chunks == nil {
		t.Fatal("no iCCP chunk")
	}
	chunks = append(chunks, pngChunk("eXIf", exif)...)
	chunks = append(chunks, pngChunk("iTXt", append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), xmp...))...)
	chunks = append(chunks, pngChunk("pHYs", []byte{0, 0, 0x2e, 0x23, 0, 0, 0x2e, 0x23, 1})...) // 300 dpi
	p, err := FromBytes(in).Animated().PNG().ToBytes()
	if err != nil {
		t.Fatal(err)
	}
	const ihdr = 8 + 25
	apng := append(append(append([]byte(nil), p[:ihdr]...), chunks...), p[ihdr:]...)

	var webp bytes.Buffer
	mw := webpstream.NewMetaWriter(&webp, pipeline.Meta{ICC: ProfileDisplayP3(), Exif: exif, Xmp: xmp})
	if err := FromBytes(in).Animated().WebP(WebPOptions{Lossless: true}).ToWriter(mw); err != nil {
		t.Fatal(err)
	}
	if err := mw.Finish(); err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"png": apng, "webp": webp.Bytes()}
}

// TestAnimationColours: the frames of an animation with a colour profile
// are converted to sRGB as a still image is by ToSRGB, whatever the output
// and whether or not ToSRGB asks for it, and the output has no profile;
// StripICC leaves them as they are.
func TestAnimationColours(t *testing.T) {
	for name, in := range metaAnimations(t, 1) {
		first := func(m *Image) image.Image {
			t.Helper()
			got, err := m.ToImage()
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		want, plain := first(FromBytes(in).ToSRGB()), first(FromBytes(in))
		differ := false
		for x := 0; x < 96; x++ {
			a, b := color.NRGBAModel.Convert(want.At(x, 20)), color.NRGBAModel.Convert(plain.At(x, 20))
			differ = differ || a != b
		}
		if !differ {
			t.Fatalf("%s: the profile changes no colour of the test's", name)
		}
		for _, c := range []struct {
			what string
			m    *Image
			want image.Image
		}{
			{"webp", FromBytes(in).Animated().WebP(WebPOptions{Lossless: true}), want},
			{"webp, ToSRGB", FromBytes(in).Animated().ToSRGB().WebP(WebPOptions{Lossless: true}), want},
			{"png", FromBytes(in).Animated().PNG(), want},
			{"gif", FromBytes(in).Animated().GIF(), want},
			{"png, StripICC", FromBytes(in).Animated().StripICC().PNG(), plain},
		} {
			what := name + " to " + c.what
			out, err := c.m.ToBytes()
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			info, err := FromBytes(out).Metadata()
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if info.HasICC || info.HasExif || info.HasXmp {
				t.Errorf("%s: profile %v, EXIF %v, XMP %v", what, info.HasICC, info.HasExif, info.HasXmp)
			}
			if fr, err := FromBytes(out).Frames(); err != nil || fr.Count != 3 {
				t.Errorf("%s: %d frames (%v)", what, fr.Count, err)
			}
			sameImage(t, what, first(FromBytes(out)), c.want)
		}
	}
}

// TestAnimationMetadata: KeepExif, KeepXmp, SetExif and Density apply to an
// animation as to a still image, one that ends up a still image too, and
// the frames are the same; AutoOrient turns every frame, as the orientation
// kept then says.
func TestAnimationMetadata(t *testing.T) {
	for name, in := range metaAnimations(t, 6) {
		for format, set := range map[string]func(m *Image) *Image{
			"webp":       func(m *Image) *Image { return m.WebP(WebPOptions{Lossless: true}) },
			"webp lossy": func(m *Image) *Image { return m.WebP() },
			"png":        func(m *Image) *Image { return m.PNG() },
		} {
			for _, still := range []bool{false, true} {
				what := fmt.Sprintf("%s to %s, still %v", name, format, still)
				chain := func() *Image {
					m := FromBytes(in).Animated()
					if still {
						// The frames are all alike.
						m = m.Crop(0, 0, 1, 1)
					}
					return set(m)
				}
				plain, err := chain().ToBytes()
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				out, err := chain().KeepExif().KeepXmp().SetExif(ExifFields{Copyright: "someone"}).ToBytes()
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				info, err := FromBytes(out).Metadata()
				if err != nil {
					t.Fatalf("%s: %v", what, err)
				}
				if !info.HasExif || !info.HasXmp || info.HasICC || info.Orientation != 6 {
					t.Errorf("%s: EXIF %v, XMP %v, profile %v, orientation %d", what, info.HasExif, info.HasXmp, info.HasICC, info.Orientation)
				}
				if e, ok, err := inspect.ReadExif(FromBytes(out)); err != nil || !ok || e.Copyright != "someone" {
					t.Errorf("%s: copyright %q (%v, %v)", what, e.Copyright, ok, err)
				}
				if x, ok, err := inspect.ReadXmp(FromBytes(out)); err != nil || !ok || !bytes.HasPrefix(x, []byte("<x:xmpmeta")) {
					t.Errorf("%s: XMP %q (%v, %v)", what, x, ok, err)
				}
				a, err := FromBytes(plain).Frames()
				if err != nil {
					t.Fatal(err)
				}
				if b, err := FromBytes(out).Frames(); err != nil || a != b {
					t.Errorf("%s: frames %+v, %+v without the metadata (%v)", what, b, a, err)
				}
				want, err := FromBytes(plain).ToImage()
				if err != nil {
					t.Fatal(err)
				}
				got, err := FromBytes(out).ToImage()
				if err != nil {
					t.Fatal(err)
				}
				sameImage(t, what, got, want)
			}

			out, err := set(FromBytes(in).Animated().AutoOrient().KeepExif()).ToBytes()
			if err != nil {
				t.Fatal(err)
			}
			info, err := FromBytes(out).Metadata()
			if err != nil {
				t.Fatal(err)
			}
			if info.Width != 64 || info.Height != 96 || info.Orientation != 1 {
				t.Errorf("%s to %s, AutoOrient: %dx%d, orientation %d", name, format, info.Width, info.Height, info.Orientation)
			}
		}
	}
	in := metaAnimations(t, 1)["png"]
	for _, c := range []struct {
		m    *Image
		want float64
	}{
		{FromBytes(in).Animated(), 300},
		{FromBytes(in).Animated().Density(72), 72},
		{FromBytes(in).Animated().Density(0), 0},
	} {
		out, err := c.m.PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		info, err := FromBytes(out).Metadata()
		if err != nil || info.Density < c.want-0.1 || info.Density > c.want+0.1 {
			t.Errorf("resolution %v, want %v (%v)", info.Density, c.want, err)
		}
	}
}

// TestAnimationExact: Exact keeps the colour under the transparent pixels
// of an animation too.
func TestAnimationExact(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < len(m.Pix); i += 4 {
		copy(m.Pix[i:], []uint8{200, 100, 50, 255})
		if i/4%32 < 16 {
			m.Pix[i+3] = 0
		}
	}
	still, err := FromImage(m).PNG().ToBytes()
	if err != nil {
		t.Fatal(err)
	}
	for _, exact := range []bool{false, true} {
		out, err := FromBytes(apng(t, still, 0)).Animated().WebP(WebPOptions{Lossless: true, Exact: exact}).ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		got, err := FromBytes(out).ToImage()
		if err != nil {
			t.Fatal(err)
		}
		c := color.NRGBAModel.Convert(got.At(2, 2)).(color.NRGBA)
		if want := (color.NRGBA{200, 100, 50, 0}); c.A != 0 || exact != (c == want) {
			t.Errorf("exact %v: %v", exact, c)
		}
	}
}

// TestAPNGGarbage: an APNG is written without making the compressor and
// its buffers anew for each of the ways every frame is tried in: that was
// hundreds of megabytes for a short animation, and the heap could grow to
// several times its size.
func TestAPNGGarbage(t *testing.T) {
	in := encodeAll(t, movingAnimation(400, 300, 20, false))
	for _, threads := range []int{1, 5} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if err := FromBytes(in).Threads(threads).Animated().PNG().ToWriter(io.Discard); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		n := (after.TotalAlloc - before.TotalAlloc) >> 20
		t.Logf("%d threads: %dMB allocated", threads, n)
		if n > 60 {
			t.Errorf("%d threads: %dMB allocated", threads, n)
		}
	}
}
