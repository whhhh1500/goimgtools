package tests

import (
	"bytes"
	"errors"
	"go/build"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/gif"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/internal/testutil"
)

// TestBMPAndTIFFOutput: the files are the ones the x/image encoders write
// for the same pixels, whether chosen by method or by file extension; but a
// TIFF of an opaque image, which is RGB where x/image writes RGBA (three
// samples a pixel, the same pixels), and of an image with transparency in
// its palette, which is what x/image writes for the same pixels as NRGBA
// (of the palette it loses the transparency). With Deflate they are what
// x/image writes with Go 1.27; before it compress/flate gives other bytes,
// which decode to the same.
func TestBMPAndTIFFOutput(t *testing.T) {
	newFlate := slices.Contains(build.Default.ReleaseTags, "go1.27")
	imgs := testutil.Images(97, 61)
	imgs["paletted-opaque"] = opaquePalette(imgs["paletted"])
	dir := t.TempDir()
	for _, name := range []string{"nrgba", "rgba-opaque", "gray", "gray16", "paletted", "paletted-opaque", "nrgba64"} {
		in := pngBytes(t, imgs[name])
		dec := decodePNG(t, in)
		tdec := dec
		if name == "paletted" {
			tdec = toNRGBA(dec)
		}
		enc := func(f func(*bytes.Buffer) error) []byte {
			var b bytes.Buffer
			if err := f(&b); err != nil {
				t.Fatal(err)
			}
			return b.Bytes()
		}
		cases := []struct {
			what string
			got  func() ([]byte, error)
			want []byte
		}{
			{"BMP()", func() ([]byte, error) { return FromBytes(in).BMP().ToBytes() },
				enc(func(b *bytes.Buffer) error { return bmp.Encode(b, dec) })},
			{"TIFF()", func() ([]byte, error) { return FromBytes(in).TIFF().ToBytes() },
				enc(func(b *bytes.Buffer) error { return tiff.Encode(b, tdec, nil) })},
			{"TIFF(deflate)", func() ([]byte, error) {
				return FromBytes(in).TIFF(TIFFOptions{Compression: TIFFDeflate}).ToBytes()
			}, enc(func(b *bytes.Buffer) error { return tiff.Encode(b, tdec, &tiff.Options{Compression: tiff.Deflate}) })},
			{".bmp", func() ([]byte, error) {
				p := filepath.Join(dir, name+".bmp")
				if err := FromBytes(in).ToFile(p); err != nil {
					return nil, err
				}
				return os.ReadFile(p)
			}, enc(func(b *bytes.Buffer) error { return bmp.Encode(b, dec) })},
			{".tif", func() ([]byte, error) {
				p := filepath.Join(dir, name+".tif")
				if err := FromBytes(in).ToFile(p); err != nil {
					return nil, err
				}
				return os.ReadFile(p)
			}, enc(func(b *bytes.Buffer) error { return tiff.Encode(b, tdec, nil) })},
		}
		for _, c := range cases {
			got, err := c.got()
			if err != nil {
				t.Fatalf("%s %s: %v", name, c.what, err)
			}
			if name == "rgba-opaque" && strings.Contains(strings.ToLower(c.what), "tif") {
				if spp := tiffSamples(t, got); spp != 3 {
					t.Errorf("%s %s: %d samples a pixel, want 3", name, c.what, spp)
				}
				m, err := tiff.Decode(bytes.NewReader(got))
				if err != nil {
					t.Fatalf("%s %s: %v", name, c.what, err)
				}
				sameImage(t, name+" "+c.what, m, dec)
				if !strings.Contains(c.what, "deflate") && len(got) > len(c.want)-97*61+64 {
					t.Errorf("%s %s: %d bytes, the RGBA file %d", name, c.what, len(got), len(c.want))
				}
				continue
			}
			same := bytes.Equal(got, c.want)
			if !same && !newFlate && c.what == "TIFF(deflate)" {
				m, err := tiff.Decode(bytes.NewReader(got))
				if err != nil {
					t.Fatalf("%s %s: %v", name, c.what, err)
				}
				ref, err := tiff.Decode(bytes.NewReader(c.want))
				if err != nil {
					t.Fatal(err)
				}
				same = reflect.DeepEqual(m, ref)
			}
			if !same {
				t.Errorf("%s %s: differs from the x/image encoder", name, c.what)
			}
		}
	}
	// After a chain, and back in again: a round trip keeps the pixels.
	// (An opaque image: what BMP does with partial transparency is the
	// x/image encoder's business and is covered by the byte comparison.)
	in := pngBytes(t, imgs["rgba-opaque"])
	for _, f := range []func(*Image) *Image{
		func(m *Image) *Image { return m.BMP() },
		func(m *Image) *Image { return m.TIFF(TIFFOptions{Compression: TIFFDeflate}) },
	} {
		out, err := f(FromBytes(in).Resize(40, 0).Rotate(90)).ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		back, err := FromBytes(out).PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		want, err := FromBytes(in).Resize(40, 0).Rotate(90).PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		sameImage(t, "round trip", decodePNG(t, back), decodePNG(t, want))
	}
	if _, err := FromBytes(in).TIFF(TIFFOptions{Compression: 9}).ToBytes(); err == nil {
		t.Error("unknown TIFF compression accepted")
	}
}

// TestGIFOutput: colours chosen for the image by default, the standard
// library's file with the fixed palette.
func TestGIFOutput(t *testing.T) {
	imgs := testutil.Images(97, 61)
	for _, name := range []string{"nrgba", "rgba-opaque", "gray", "paletted"} {
		in := pngBytes(t, imgs[name])
		dec := decodePNG(t, in)
		for _, colors := range []int{0, 16, 256} {
			got, err := FromBytes(in).GIF(GIFOptions{Colors: colors, FixedPalette: true}).ToBytes()
			if err != nil {
				t.Fatalf("%s %d colours: %v", name, colors, err)
			}
			var want bytes.Buffer
			if err := gif.Encode(&want, dec, &gif.Options{NumColors: colors}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want.Bytes()) {
				t.Errorf("%s %d colours: with the fixed palette the file differs from gif.Encode", name, colors)
			}
			// Without dithering: gif.Encode drawing with draw.Src.
			got, err = FromBytes(in).GIF(GIFOptions{Colors: colors, FixedPalette: true, NoDither: true}).ToBytes()
			if err != nil {
				t.Fatal(err)
			}
			want.Reset()
			if err := gif.Encode(&want, dec, &gif.Options{NumColors: colors, Drawer: stddraw.Src}); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want.Bytes()) {
				t.Errorf("%s %d colours: with the fixed palette and no dithering the file differs from gif.Encode with draw.Src", name, colors)
			}
		}
	}
	// By default the colours are chosen for the image: far closer to it.
	photo := photoLike(320, 240)
	in0 := pngBytes(t, photo)
	fixed, _ := FromBytes(in0).GIF(GIFOptions{FixedPalette: true}).ToBytes()
	for _, o := range []GIFOptions{{}, {Colors: 64}, {NoDither: true}} {
		got, err := FromBytes(in0).GIF(o).ToBytes()
		if err != nil {
			t.Fatalf("%+v: %v", o, err)
		}
		g, err := gif.Decode(bytes.NewReader(got))
		if err != nil {
			t.Fatal(err)
		}
		limit := 256
		if o.Colors != 0 {
			limit = o.Colors
		}
		if n := len(g.(*image.Paletted).Palette); n > limit {
			t.Errorf("%+v: %d palette entries", o, n)
		}
		f, _ := gif.Decode(bytes.NewReader(fixed))
		if d, df := meanDiff(g, photo), meanDiff(f, photo); d > df/2 {
			t.Errorf("%+v: mean difference %.2f levels, the fixed palette gives %.2f", o, d, df)
		}
	}
	// Transparency is all or nothing: what was mostly transparent is
	// transparent, what was mostly opaque is opaque and keeps its colour.
	soft := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	for y := 0; y < 40; y++ {
		for x := 0; x < 120; x++ {
			soft.SetNRGBA(x, y, color.NRGBA{200, uint8(4 * y), 30, uint8(x * 255 / 119)})
		}
	}
	got, err := FromBytes(pngBytes(t, soft)).GIF().ToBytes()
	if err != nil {
		t.Fatal(err)
	}
	g, err := gif.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		x      int
		opaque bool
	}{{0, false}, {40, false}, {80, true}, {119, true}} {
		r, _, _, a := g.At(c.x, 20).RGBA()
		if (a == 0xffff) != c.opaque || (a != 0 && a != 0xffff) {
			t.Errorf("pixel %d: alpha %#x", c.x, a)
		}
		if c.opaque && (r>>8 < 180 || r>>8 > 220) {
			t.Errorf("pixel %d: red %d, the source has 200", c.x, r>>8)
		}
	}
	// An image that is already a palette with few enough colours is
	// written as it is, either way.
	pal := color.Palette{color.NRGBA{}, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 160, 0, 255}, color.RGBA{0, 0, 255, 255}, color.RGBA{250, 250, 250, 255}}
	flag := image.NewPaletted(image.Rect(0, 0, 60, 40), pal)
	for y := 0; y < 40; y++ {
		for x := 0; x < 60; x++ {
			flag.SetColorIndex(x, y, uint8((x/12+y/10)%5))
		}
	}
	pin := pngBytes(t, flag)
	a, _ := FromBytes(pin).GIF().ToBytes()
	b, _ := FromBytes(pin).GIF(GIFOptions{FixedPalette: true}).ToBytes()
	if !bytes.Equal(a, b) {
		t.Error("a paletted image is written differently with and without the fixed palette")
	}
	if back, err := gif.Decode(bytes.NewReader(a)); err != nil {
		t.Fatal(err)
	} else {
		sameImage(t, "paletted image as GIF", back, flag)
	}
	in := pngBytes(t, imgs["nrgba"])
	p := filepath.Join(t.TempDir(), "out.gif")
	if err := FromBytes(in).Resize(30, 0).ToFile(p); err != nil {
		t.Fatal(err)
	}
	if info, err := Open(p).Metadata(); err != nil || info.Format != "gif" || info.Width != 30 {
		t.Fatalf("written GIF: %+v, %v", info, err)
	}
	if _, err := FromBytes(in).GIF(GIFOptions{Colors: 300}).ToBytes(); err == nil {
		t.Error("300 colours accepted")
	}
}

// TestWebPOutput: lossless keeps every pixel, lossy is close and smaller,
// transparency survives both, and the files read back through this module
// and through the x/image decoder alike.
func TestWebPOutput(t *testing.T) {
	smooth := image.NewNRGBA(image.Rect(0, 0, 240, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 240; x++ {
			a := uint8(255)
			if x < 60 {
				a = uint8(x * 4)
			}
			smooth.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y + 40), uint8((x + y) / 2), a})
		}
	}
	opaque := image.NewRGBA(smooth.Bounds())
	stddraw.Draw(opaque, opaque.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
	stddraw.Draw(opaque, opaque.Bounds(), smooth, image.Point{}, stddraw.Over)
	// The x/image decoder, with the colours of lossy images as libwebp's.
	xdecode := func(b []byte) image.Image {
		t.Helper()
		m, err := webpRGB(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for name, src := range map[string]image.Image{"transparent": smooth, "opaque": opaque} {
		in := pngBytes(t, src)
		// Lossless: exact, also through our own decoder.
		ll, err := FromBytes(in).WebP(WebPOptions{Lossless: true}).ToBytes()
		if err != nil {
			t.Fatalf("%s lossless: %v", name, err)
		}
		sameImage(t, name+" lossless (x/image)", xdecode(ll), src)
		back, err := FromBytes(ll).PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		sameImage(t, name+" lossless (own decoder)", decodePNG(t, back), src)
		if info, err := FromBytes(ll).Metadata(); err != nil || info.Format != "webp" || info.Width != 240 {
			t.Errorf("%s lossless: Metadata %+v, %v", name, info, err)
		}
		// Lossy: near the source, better at higher quality, smaller than lossless.
		var last float64 = 1e9
		for _, q := range []int{95, 75, 30} {
			ly, err := FromBytes(in).WebP(WebPOptions{Quality: q}).ToBytes()
			if err != nil {
				t.Fatalf("%s q%d: %v", name, q, err)
			}
			got := xdecode(ly)
			if got.Bounds().Size() != src.Bounds().Size() {
				t.Fatalf("%s q%d: size %v", name, q, got.Bounds().Size())
			}
			// Compare on white, so transparent areas count by what shows.
			flat := image.NewRGBA(src.Bounds())
			stddraw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, stddraw.Src)
			stddraw.Draw(flat, flat.Bounds(), got, got.Bounds().Min, stddraw.Over)
			d := meanDiff(flat, opaque)
			if limit := map[int]float64{95: 1, 75: 1.5, 30: 3}[q]; d > limit {
				t.Errorf("%s q%d: mean difference %.2f levels", name, q, d)
			}
			if float64(len(ly)) > last {
				t.Errorf("%s q%d: %d bytes, larger than at the higher quality", name, q, len(ly))
			}
			last = float64(len(ly))
			if name == "transparent" {
				// Transparency is kept exactly.
				for _, p := range []image.Point{{0, 0}, {30, 80}, {59, 159}, {100, 100}} {
					_, _, _, a1 := got.At(p.X, p.Y).RGBA()
					_, _, _, a2 := src.At(p.X, p.Y).RGBA()
					if a1 != a2 {
						t.Errorf("q%d: alpha at %v = %#x, want %#x", q, p, a1, a2)
					}
				}
			}
		}
		// A lossy file read back by this module shows what x/image shows.
		ly, _ := FromBytes(in).WebP().ToBytes()
		back, err = FromBytes(ly).PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		if d := meanDiff(decodePNG(t, back), xdecode(ly)); name == "opaque" && d > 0.01 {
			t.Errorf("%s: own decoder differs from x/image by %.3f levels", name, d)
		}
	}
	// By extension, after a chain, and under a small memory limit.
	in := pngBytes(t, testutil.Images(613, 457)["rgba-opaque"])
	dir := t.TempDir()
	p := filepath.Join(dir, "out.webp")
	if err := FromBytes(in).Resize(300, 0).MemoryLimit(2 << 20).TempDir(dir).ToFile(p); err != nil {
		t.Fatal(err)
	}
	if info, err := Open(p).Metadata(); err != nil || info.Format != "webp" || info.Width != 300 {
		t.Errorf("out.webp: %+v, %v", info, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 1 {
		t.Errorf("temp files left: %v", left)
	}
	for _, bad := range []WebPOptions{{Quality: 101}, {Quality: -3}} {
		if _, err := FromBytes(in).WebP(bad).ToBytes(); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// tiffSamples is the SamplesPerPixel of the first directory of a little-endian
// TIFF.
func tiffSamples(t *testing.T, b []byte) int {
	t.Helper()
	le := func(p []byte) int {
		v := 0
		for i := len(p) - 1; i >= 0; i-- {
			v = v<<8 | int(p[i])
		}
		return v
	}
	if len(b) < 8 || string(b[:2]) != "II" {
		t.Fatal("not a little-endian TIFF")
	}
	off := le(b[4:8])
	n := le(b[off : off+2])
	for i := 0; i < n; i++ {
		e := b[off+2+12*i:]
		if le(e[:2]) == 277 {
			return le(e[8:10])
		}
	}
	return 1
}

// TestFileOutputInPlace: written to a file, BMP rows and the compressed
// data of a TIFF go to their places in it, the header filled in at the
// end, rather than through a temporary file: with a temporary directory
// that cannot be written and data larger than the part of the limit that
// may be staged, the files are the bytes written through a writer.
func TestFileOutputInPlace(t *testing.T) {
	img := testutil.Natural(1500, 1000, 3)
	dir := t.TempDir()
	missing := filepath.Join(dir, "no", "such", "dir")
	for _, c := range []struct {
		name string
		f    func(*Image) *Image
	}{
		{"bmp", func(m *Image) *Image { return m.BMP() }},
		{"grey.bmp", func(m *Image) *Image { return m.Grayscale().BMP() }},
		{"deflate.tif", func(m *Image) *Image { return m.TIFF(TIFFOptions{Compression: TIFFDeflate, Predictor: true}) }},
		{"lzw.tif", func(m *Image) *Image { return m.TIFF(TIFFOptions{Compression: TIFFLZW}) }},
		{"tiled.tif", func(m *Image) *Image { return m.TIFF(TIFFOptions{Compression: TIFFDeflate, Tile: 256}) }},
	} {
		want, err := c.f(FromImage(img)).ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, c.name)
		if err := c.f(FromImage(img).MemoryLimit(16 << 20).TempDir(missing)).ToFile(p); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: %d bytes, through a writer %d", c.name, len(got), len(want))
		}
	}
}

// TestToBytesLarge: ToBytes gives what ToWriter writes, in a slice of that
// size, whether the output stays in memory or goes through a temporary
// file, and with no place for one; no file is left, nor after a run that
// fails once there is one.
func TestToBytesLarge(t *testing.T) {
	rng := rand.New(rand.NewPCG(61, 62))
	noise := func(w, h int) *image.NRGBA {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range m.Pix {
			m.Pix[i] = byte(rng.Uint32()) | byte(i&3/3*255)
		}
		return m
	}
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	for _, c := range []struct {
		name string
		m    *Image
		big  bool
	}{
		{"a small PNG", FromImage(noise(200, 100)).PNG(), false},
		{"a large PNG", FromImage(noise(900, 700)).PNG(), true},
		{"a large JPEG", FromImage(noise(1800, 1500)).JPEG(JPEGOptions{Quality: 95}), true},
	} {
		var want bytes.Buffer
		if err := c.m.ToWriter(&want); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if big := want.Len() > 1<<20; big != c.big {
			t.Fatalf("%s: %d bytes", c.name, want.Len())
		}
		for _, at := range []string{dir, missing} {
			for _, limit := range []int64{16 << 20, 0, 1 << 30} {
				got, err := c.m.TempDir(at).MemoryLimit(limit).ToBytes()
				if err != nil {
					t.Fatalf("%s, limit %d, %s: %v", c.name, limit, at, err)
				}
				if !bytes.Equal(got, want.Bytes()) || cap(got) > len(got)+len(got)/8+64 {
					t.Errorf("%s, limit %d, %s: %d bytes in a slice of %d, through a writer %d", c.name, limit, at, len(got), cap(got), want.Len())
				}
			}
		}
	}
	// An input that ends early, once more than 1MB has been written.
	var whole bytes.Buffer
	if err := FromImage(noise(1800, 1500)).JPEG(JPEGOptions{Quality: 95}).ToWriter(&whole); err != nil {
		t.Fatal(err)
	}
	if got, err := FromBytes(whole.Bytes()[:whole.Len()*4/5]).TempDir(dir).PNG().ToBytes(); err == nil || got != nil {
		t.Errorf("a truncated input: %d bytes, %v", len(got), err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("%d files left", len(es))
	}
}

// TestFileOutputMissingDir: written into a directory that is not there,
// the error names the file asked for (not the temporary file beside it it
// would have been written to) and is fs.ErrNotExist; nothing is left.
func TestFileOutputMissingDir(t *testing.T) {
	dir := t.TempDir()
	img := testutil.Natural(40, 30, 3)
	for _, name := range []string{"a.png", "a.jpg", "tiles.zip"} {
		p := filepath.Join(dir, "missing", name)
		err := FromImage(img).ToFile(p)
		if err == nil || !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), p) || strings.Contains(err.Error(), ".goimgtools-") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("%d files left", len(es))
	}
}
