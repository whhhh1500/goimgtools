package webpstream

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"golang.org/x/image/webp"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// testFiles returns every *.webp of the golang.org/x/image testdata.
func testFiles(t testing.TB) map[string][]byte {
	dir := testutil.XImageTestdata()
	if dir == "" {
		t.Skip("golang.org/x/image testdata not found")
	}
	names, err := filepath.Glob(filepath.Join(dir, "*.webp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < 17 {
		t.Fatalf("found %d webp files, want at least 17", len(names))
	}
	files := map[string][]byte{}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(name)] = data
	}
	return files
}

// reference decodes with golang.org/x/image/webp, and makes a lossless image
// opaque whose header says it has no alpha (the documented difference; only
// a damaged file has other alpha). panicked reports that the reference
// decoder itself panicked.
func reference(data []byte) (m image.Image, err error, panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			m, err, panicked = nil, fmt.Errorf("panic: %v", r), true
		}
	}()
	m, err = webp.Decode(bytes.NewReader(data))
	if n, ok := m.(*image.NRGBA); ok && err == nil {
		if at := alphaBit(data); at >= 0 && data[at]&0x10 == 0 {
			for i := 3; i < len(n.Pix); i += 4 {
				n.Pix[i] = 0xff
			}
		}
	}
	return m, err, false
}

// alphaBit is where the byte of the VP8L chunk's header is whose bit 4 says
// that the image has alpha, or -1 in a file without one.
func alphaBit(data []byte) int {
	for p := int64(12); p+13 <= int64(len(data)); {
		if string(data[p:p+4]) == "VP8L" {
			return int(p) + 12
		}
		n := int64(binary.LittleEndian.Uint32(data[p+4:]))
		p += 8 + n + n&1
	}
	return -1
}

// TestAlphaHint: a lossless image is opaque when its header says that it has
// no alpha, whole and scaled, as libwebp's has_alpha has dwebp and libvips
// leave it out; also when alpha is coded.
func TestAlphaHint(t *testing.T) {
	for name, hints := range map[string][]bool{"tux.lossless.webp": {true, false}, "gopher-doc.8bpp.lossless.webp": {false}} {
		data := bytes.Clone(testFiles(t)[name])
		at := alphaBit(data)
		if hints[0] != (data[at]&0x10 != 0) {
			t.Fatalf("%s: alpha %v in the header", name, !hints[0])
		}
		for i, hint := range hints {
			if i > 0 {
				data[at] ^= 0x10
			}
			for _, scale := range []bool{false, true} {
				env := pipeline.NewEnv(0, t.TempDir())
				src, err := Open(bytes.NewReader(data), int64(len(data)), env)
				if err != nil {
					t.Fatal(err)
				}
				if b := src.Bounds(); scale && !src.(*source).ScaleOnLoad(b.Dx()/3, b.Dy()/3) {
					t.Fatalf("%s: not scaled", name)
				}
				if got := pipeline.IsOpaque(src); got == hint {
					t.Errorf("%s: opaque %v where the header says alpha %v", name, got, hint)
				}
				m, err := pipeline.Collect(src)
				src.Close()
				if err != nil {
					t.Fatal(err)
				}
				if got := m.(*image.NRGBA).Opaque(); got == hint {
					t.Errorf("%s (scaled %v): pixels opaque %v where the header says alpha %v", name, scale, got, hint)
				}
			}
		}
	}
}

// stream decodes with this package and checks the Source bookkeeping.
func stream(t testing.TB, data []byte, env *pipeline.Env) (m image.Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("panic: %v\n%s", r, debug.Stack())
			m, err = nil, fmt.Errorf("panic: %v", r)
		}
	}()
	src, err := Open(bytes.NewReader(data), int64(len(data)), env)
	if err != nil {
		return nil, err
	}
	m, err = pipeline.Collect(src)
	if cerr := src.Close(); cerr != nil {
		t.Errorf("Close: %v", cerr)
	}
	if cerr := src.Close(); cerr != nil {
		t.Errorf("second Close: %v", cerr)
	}
	if used := env.Budget.Used(); used != 0 {
		t.Errorf("budget still has %d bytes reserved after Close", used)
	}
	return m, err
}

func ycbcrDiff(got, want *image.YCbCr) string {
	b := want.Rect
	if got.SubsampleRatio != want.SubsampleRatio {
		return fmt.Sprintf("subsample ratio %v, want %v", got.SubsampleRatio, want.SubsampleRatio)
	}
	w := b.Dx()
	cw := (b.Max.X+1)/2 - b.Min.X/2
	for y := b.Min.Y; y < b.Max.Y; y++ {
		if !bytes.Equal(got.Y[got.YOffset(b.Min.X, y):][:w], want.Y[want.YOffset(b.Min.X, y):][:w]) {
			return fmt.Sprintf("Y differs in row %d", y)
		}
		if !bytes.Equal(got.Cb[got.COffset(b.Min.X, y):][:cw], want.Cb[want.COffset(b.Min.X, y):][:cw]) {
			return fmt.Sprintf("Cb differs in row %d", y)
		}
		if !bytes.Equal(got.Cr[got.COffset(b.Min.X, y):][:cw], want.Cr[want.COffset(b.Min.X, y):][:cw]) {
			return fmt.Sprintf("Cr differs in row %d", y)
		}
	}
	return ""
}

// diff describes the first difference between got and want, or returns "".
func diff(got, want image.Image) string {
	if got.Bounds() != want.Bounds() {
		return fmt.Sprintf("bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	b := want.Bounds()
	switch want := want.(type) {
	case *image.YCbCr:
		got, ok := got.(*image.YCbCr)
		if !ok {
			return fmt.Sprintf("type %T, want %T", got, want)
		}
		return ycbcrDiff(got, want)
	case *image.NYCbCrA:
		got, ok := got.(*image.NYCbCrA)
		if !ok {
			return fmt.Sprintf("type %T, want %T", got, want)
		}
		if d := ycbcrDiff(&got.YCbCr, &want.YCbCr); d != "" {
			return d
		}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if !bytes.Equal(got.A[got.AOffset(b.Min.X, y):][:b.Dx()], want.A[want.AOffset(b.Min.X, y):][:b.Dx()]) {
				return fmt.Sprintf("A differs in row %d", y)
			}
		}
		return ""
	case *image.NRGBA:
		got, ok := got.(*image.NRGBA)
		if !ok {
			return fmt.Sprintf("type %T, want %T", got, want)
		}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			if !bytes.Equal(got.Pix[got.PixOffset(b.Min.X, y):][:4*b.Dx()], want.Pix[want.PixOffset(b.Min.X, y):][:4*b.Dx()]) {
				return fmt.Sprintf("pixels differ in row %d", y)
			}
		}
		return ""
	}
	return fmt.Sprintf("unexpected reference type %T", want)
}

// setBandRows forces the strip height for the duration of a test.
func setBandRows(t testing.TB, n int) {
	old := testBandRows
	testBandRows = n
	t.Cleanup(func() { testBandRows = old })
}

// check decodes data both ways and compares: an error where the reference
// has one, the same pixels where it has none.
func check(t *testing.T, what string, data []byte) {
	t.Helper()
	want, werr, panicked := reference(data)
	got, gerr := stream(t, data, pipeline.NewEnv(0, t.TempDir()))
	// Scaled, the image fails where it fails whole.
	if ok, serr := scaledStream(t, data); ok && (serr == nil) != (gerr == nil) {
		t.Errorf("%s: scaled decoding gives %v, whole %v", what, serr, gerr)
	}
	if panicked {
		return // The reference is no guide; not panicking ourselves is enough.
	}
	if werr != nil {
		if gerr == nil {
			t.Errorf("%s: decoded, but golang.org/x/image/webp fails with: %v", what, werr)
		}
		return
	}
	if want.Bounds().Empty() {
		// Documented difference: a lossy frame of zero width or height is an
		// error here and an empty image there.
		if gerr == nil {
			t.Errorf("%s: decoded an image that has no pixels", what)
		}
		return
	}
	if gerr != nil {
		t.Errorf("%s: %v, but golang.org/x/image/webp decodes it", what, gerr)
		return
	}
	if d := diff(got, want); d != "" {
		t.Errorf("%s: %s", what, d)
	}
}

func TestXImageFiles(t *testing.T) {
	for name, data := range testFiles(t) {
		for _, rows := range []int{0, 1, 7, 16, 48} {
			t.Run(fmt.Sprintf("%s/rows=%d", name, rows), func(t *testing.T) {
				setBandRows(t, rows)
				check(t, name, data)

				src, err := Open(bytes.NewReader(data), int64(len(data)), pipeline.NewEnv(0, t.TempDir()))
				if err != nil {
					t.Fatal(err)
				}
				defer src.Close()
				cfg, err := webp.DecodeConfig(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				// The color model is that of the decoded image. (For a VP8X
				// file with the alpha flag and a VP8L chunk, DecodeConfig says
				// NYCbCrA, going by the VP8X header alone, but Decode returns
				// an *image.NRGBA.)
				ref, _, _ := reference(data)
				if src.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) || src.ColorModel() != ref.ColorModel() {
					t.Errorf("header says %v %v, want %dx%d %v", src.Bounds(), src.ColorModel(), cfg.Width, cfg.Height, ref.ColorModel())
				}
				_, opaque := ref.(*image.YCbCr)
				if at := alphaBit(data); at >= 0 {
					opaque = data[at]&0x10 == 0
				}
				if pipeline.IsOpaque(src) != opaque {
					t.Errorf("Opaque() = %v, want %v", pipeline.IsOpaque(src), opaque)
				}
				// Strips must be contiguous, full width, and no taller than asked.
				y := 0
				for {
					m, err := src.Next()
					if err != nil {
						break
					}
					b := m.Bounds()
					if b.Min.Y != y || b.Min.X != 0 || b.Max.X != cfg.Width || b.Empty() {
						t.Fatalf("strip %v after row %d", b, y)
					}
					y = b.Max.Y
				}
				if y != cfg.Height {
					t.Errorf("strips end at row %d, want %d", y, cfg.Height)
				}
			})
		}
	}
}

// TestTruncated cuts every file short at many offsets.
func TestTruncated(t *testing.T) {
	for name, data := range testFiles(t) {
		t.Run(name, func(t *testing.T) {
			setBandRows(t, 16)
			offsets := map[int]bool{}
			for i := 0; i < 64 && i < len(data); i++ {
				offsets[i] = true
			}
			for i := 0; i < 60; i++ {
				offsets[len(data)*i/60] = true
			}
			for i := 1; i <= 12 && i < len(data); i++ {
				offsets[len(data)-i] = true
			}
			for off := range offsets {
				check(t, fmt.Sprintf("%s cut at %d of %d", name, off, len(data)), data[:off])
			}
		})
	}
}

// TestCorrupt changes single bytes.
func TestCorrupt(t *testing.T) {
	n := 150
	if testing.Short() {
		n = 30
	}
	for name, data := range testFiles(t) {
		t.Run(name, func(t *testing.T) {
			setBandRows(t, 16)
			rnd := rand.New(rand.NewSource(int64(len(data))))
			buf := make([]byte, len(data))
			for i := 0; i < n; i++ {
				// A third of the changes go to the headers at the front.
				off := rnd.Intn(len(data))
				if i%3 == 0 {
					off = rnd.Intn(min(len(data), 160))
				}
				copy(buf, data)
				buf[off] ^= byte(1 + rnd.Intn(255))
				check(t, fmt.Sprintf("%s with byte %d changed to %#02x", name, off, buf[off]), buf)
			}
		})
	}
}

// chunk builds a RIFF chunk.
func chunk(id string, data []byte) []byte {
	b := append([]byte(id), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(data)))
	b = append(b, data...)
	if len(data)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// animated builds an animated WebP of a canvas w x h whose frames are the
// image chunks of the still files (their ALPH, VP8 and VP8L chunks), at
// the given places, each shown for 70ms; then an EXIF chunk.
func animated(t testing.TB, w, h, loop int, stills [][]byte, at []image.Point) []byte {
	vp8x := make([]byte, 10)
	vp8x[0] = flagAnim | flagEXIF
	put24 := func(b []byte, v int) { b[0], b[1], b[2] = byte(v), byte(v>>8), byte(v>>16) }
	put24(vp8x[4:], w-1)
	put24(vp8x[7:], h-1)
	anim := make([]byte, 6)
	binary.LittleEndian.PutUint16(anim[4:], uint16(loop))
	body := append([]byte("WEBP"), chunk("VP8X", vp8x)...)
	body = append(body, chunk("ANIM", anim)...)
	for i, still := range stills {
		cfg, err := webp.DecodeConfig(bytes.NewReader(still))
		if err != nil {
			t.Fatal(err)
		}
		hdr := make([]byte, 16)
		put24(hdr[0:], at[i].X/2)
		put24(hdr[3:], at[i].Y/2)
		put24(hdr[6:], cfg.Width-1)
		put24(hdr[9:], cfg.Height-1)
		put24(hdr[12:], 70)
		hdr[15] = 2 // no blending
		ids, bodies := chunks(t, still)
		for j, id := range ids {
			if id == "ALPH" || id == "VP8 " || id == "VP8L" {
				hdr = append(hdr, chunk(id, bodies[j])...)
			}
		}
		body = append(body, chunk("ANMF", hdr)...)
	}
	body = append(body, chunk("EXIF", []byte("II*\x00\x08\x00\x00\x00\x00\x00"))...)
	return chunk("RIFF", body)
}

// TestAnimated: an animated file gives its first frame, as the canvas shows
// it: a frame covering the canvas decodes as the still file does, a smaller
// one is put at its place on a transparent canvas.
func TestAnimated(t *testing.T) {
	files := testFiles(t)
	setBandRows(t, 16)
	for _, name := range []string{"blue-purple-pink.lossy.webp", "yellow_rose.lossy-with-alpha.webp", "gopher-doc.with-alpha.lossless.webp"} {
		still := files[name]
		want, err, _ := reference(still)
		if err != nil {
			t.Fatal(err)
		}
		b := want.Bounds()
		second := files["tux.lossless.webp"]

		// The whole canvas: the same pixels, of the same kind.
		data := animated(t, b.Dx(), b.Dy(), 3, [][]byte{still, still}, []image.Point{{}, {}})
		got, err := stream(t, data, pipeline.NewEnv(0, t.TempDir()))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if d := diff(got, want); d != "" {
			t.Errorf("%s on its own canvas: %s", name, d)
		}
		a, err := ReadAnimation(bytes.NewReader(data), int64(len(data)))
		if err != nil || a != (Animation{Frames: 2, Duration: 140 * time.Millisecond, LoopCount: 3, Width: b.Dx(), Height: b.Dy()}) {
			t.Errorf("%s: ReadAnimation %+v, %v", name, a, err)
		}

		// On a larger canvas, followed by a frame that is not shown.
		at := image.Pt(6, 34)
		data = animated(t, b.Dx()+10, b.Dy()+60, 0, [][]byte{still, second}, []image.Point{at, {}})
		src, err := Open(bytes.NewReader(data), int64(len(data)), pipeline.NewEnv(0, t.TempDir()))
		if err != nil {
			t.Fatalf("%s at %v: %v", name, at, err)
		}
		if pipeline.MetaOf(src).Exif == nil {
			t.Errorf("%s: the EXIF chunk after the frames is not read", name)
		}
		if pipeline.IsOpaque(src) {
			t.Errorf("%s: a canvas with transparent borders counts as opaque", name)
		}
		got, err = pipeline.Collect(src)
		src.Close()
		if err != nil {
			t.Fatalf("%s at %v: %v", name, at, err)
		}
		ref, err := Open(bytes.NewReader(still), int64(len(still)), pipeline.NewEnv(0, t.TempDir()))
		if err != nil {
			t.Fatal(err)
		}
		frame, err := pipeline.Collect(pipeline.Map(ToRGB(ref), func(*image.NRGBA) error { return nil }))
		ref.Close()
		if err != nil {
			t.Fatal(err)
		}
		g, ok := got.(*image.NRGBA)
		if !ok || g.Rect != image.Rect(0, 0, b.Dx()+10, b.Dy()+60) {
			t.Fatalf("%s at %v: %T %v", name, at, got, got.Bounds())
		}
		f := frame.(*image.NRGBA)
		for y := 0; y < g.Rect.Dy(); y++ {
			for x := 0; x < g.Rect.Dx(); x++ {
				var want [4]byte
				if p := image.Pt(x, y).Sub(at); p.In(f.Rect) {
					copy(want[:], f.Pix[f.PixOffset(p.X, p.Y):])
				}
				if px := g.Pix[g.PixOffset(x, y):][:4]; !bytes.Equal(px, want[:]) {
					t.Fatalf("%s at %v: pixel (%d, %d) is %v, want %v", name, at, x, y, px, want)
				}
			}
		}
	}

	// A frame that does not fit, and one that holds no image.
	still := files["tux.lossless.webp"]
	cfg, _ := webp.DecodeConfig(bytes.NewReader(still))
	beyond := animated(t, cfg.Width, cfg.Height, 0, [][]byte{still}, []image.Point{{2, 0}})
	if _, err := stream(t, beyond, pipeline.NewEnv(0, t.TempDir())); err != errInvalidFormat {
		t.Errorf("frame beyond the canvas: %v, want %v", err, errInvalidFormat)
	}
	empty := animated(t, cfg.Width, cfg.Height, 0, nil, nil)
	ids, bodies := chunks(t, empty)
	body := []byte("WEBP")
	for i, id := range ids {
		body = append(body, chunk(id, bodies[i])...)
		if id == "ANIM" {
			body = append(body, chunk("ANMF", append(make([]byte, 16), chunk("XMP ", nil)...))...)
		}
	}
	if _, err := stream(t, chunk("RIFF", body), pipeline.NewEnv(0, t.TempDir())); err != errInvalidFormat {
		t.Errorf("frame without an image: %v, want %v", err, errInvalidFormat)
	}
	// Every truncation of the first frame fails cleanly. (The EXIF chunk
	// after it, 18 bytes, is not needed.)
	data := animated(t, cfg.Width, cfg.Height, 0, [][]byte{still}, []image.Point{{}})
	for n := 0; n < len(data)-18; n += 7 {
		if _, err := stream(t, data[:n], pipeline.NewEnv(0, t.TempDir())); err == nil {
			t.Fatalf("truncated to %d bytes: no error", n)
		}
	}
}

// chunks splits a WebP file into its chunks: ids and data.
func chunks(t testing.TB, data []byte) (ids []string, bodies [][]byte) {
	for pos := 12; pos+8 <= len(data); {
		n := int(binary.LittleEndian.Uint32(data[pos+4:]))
		if pos+8+n > len(data) {
			t.Fatal("bad chunk")
		}
		ids = append(ids, string(data[pos:pos+4]))
		bodies = append(bodies, data[pos+8:pos+8+n])
		pos += 8 + n + n&1
	}
	return ids, bodies
}

// TestAlphaVariants rewrites the alpha chunk of the lossy-with-alpha file:
// every filter with the original VP8L-compressed data, and every filter with
// uncompressed data. The alpha values are arbitrary; only agreement with
// golang.org/x/image/webp matters.
func TestAlphaVariants(t *testing.T) {
	data := testFiles(t)["yellow_rose.lossy-with-alpha.webp"]
	ids, bodies := chunks(t, data)
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	build := func(alph []byte) []byte {
		body := []byte("WEBP")
		for i, id := range ids {
			if id == "ALPH" {
				body = append(body, chunk(id, alph)...)
			} else {
				body = append(body, chunk(id, bodies[i])...)
			}
		}
		return chunk("RIFF", body)
	}
	var orig []byte
	for i, id := range ids {
		if id == "ALPH" {
			orig = bodies[i]
		}
	}
	if orig == nil {
		t.Fatal("no ALPH chunk")
	}
	t.Logf("original ALPH flags %#02x, chunks %v", orig[0], ids)
	rnd := rand.New(rand.NewSource(1))
	raw := make([]byte, 1+cfg.Width*cfg.Height)
	for i := range raw {
		raw[i] = byte(rnd.Intn(7)) // Small residuals, so filters do not just wrap around.
	}
	for _, rows := range []int{0, 16, 48} {
		setBandRows(t, rows)
		for filter := byte(0); filter < 4; filter++ {
			alph := append([]byte(nil), orig...)
			alph[0] = alph[0]&^0x0c | filter<<2
			check(t, fmt.Sprintf("compressed alpha, filter %d, rows %d", filter, rows), build(alph))

			raw[0] = filter << 2
			file := build(raw)
			check(t, fmt.Sprintf("raw alpha, filter %d, rows %d", filter, rows), file)
			// One byte short, and extra bytes after the plane.
			check(t, fmt.Sprintf("short raw alpha, filter %d", filter), build(raw[:len(raw)-1]))
			check(t, fmt.Sprintf("long raw alpha, filter %d", filter), build(append(raw[:len(raw):len(raw)], 1, 2, 3)))
			// Make sure the valid variants really decode.
			if _, err := webp.Decode(bytes.NewReader(file)); err != nil {
				t.Fatalf("reference fails on raw alpha: %v", err)
			}
		}
	}
}

func tempFiles(t testing.TB, dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestMemory decodes the largest test images under a small budget.
func TestMemory(t *testing.T) {
	files := testFiles(t)
	for _, name := range []string{
		"blue-purple-pink-large.normal-filter.lossy.webp",
		"blue-purple-pink-large.lossless.webp",
		"yellow_rose.lossy-with-alpha.webp",
		"yellow_rose.lossless.webp",
	} {
		t.Run(name, func(t *testing.T) {
			data := files[name]
			want, err := webp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			const limit = 4 << 20
			env := pipeline.NewEnv(limit, dir)
			got, err := stream(t, data, env)
			if err != nil {
				t.Fatal(err)
			}
			if d := diff(got, want); d != "" {
				t.Error(d)
			}
			peak := env.Budget.Peak()
			t.Logf("%v: budget peak %d bytes", want.Bounds().Size(), peak)
			if peak <= 0 || peak > limit {
				t.Errorf("budget peak %d, want within (0, %d]", peak, limit)
			}
			if names := tempFiles(t, dir); len(names) != 0 {
				t.Errorf("temporary files left behind: %v", names)
			}
		})
	}
}

// TestLossyMemoryIsBounded checks that the lossy decoder's memory does not
// grow with the image height: it is far below the size of the frame.
func TestLossyMemoryIsBounded(t *testing.T) {
	data := testFiles(t)["blue-purple-pink-large.normal-filter.lossy.webp"]
	setBandRows(t, 16)
	env := pipeline.NewEnv(0, t.TempDir())
	m, err := stream(t, data, env)
	if err != nil {
		t.Fatal(err)
	}
	b := m.Bounds()
	// Two macroblock rows of 4:2:0 samples, plus line buffers and the
	// partition read windows, whatever the height.
	mbw := int64(b.Dx()+15) / 16
	if peak, most := env.Budget.Peak(), 2*384*mbw+64*mbw+(80<<10); peak > most {
		t.Errorf("budget peak %d bytes, want at most %d", peak, most)
	}
}

// TestSpill decodes the lossless files with a budget that has no room for
// optional in-memory stores, so the sub-images go to temporary files.
func TestSpill(t *testing.T) {
	for name, data := range testFiles(t) {
		t.Run(name, func(t *testing.T) {
			want, err := webp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			env := pipeline.NewEnv(64<<20, dir)
			// TryReserve keeps 1/8 of the limit free; with more than 7/8 in
			// use, only required buffers are granted.
			const held = 57 << 20
			if err := env.Budget.Reserve(held, "test"); err != nil {
				t.Fatal(err)
			}
			src, err := Open(bytes.NewReader(data), int64(len(data)), env)
			if err != nil {
				t.Fatal(err)
			}
			got, err := pipeline.Collect(src)
			if err != nil {
				t.Fatal(err)
			}
			if d := diff(got, want); d != "" {
				t.Error(d)
			}
			if err := src.Close(); err != nil {
				t.Error(err)
			}
			if used := env.Budget.Used(); used != held {
				t.Errorf("budget has %d bytes reserved after Close, want %d", used, held)
			}
			if names := tempFiles(t, dir); len(names) != 0 {
				t.Errorf("temporary files left behind: %v", names)
			}
		})
	}
}

// TestCloseEarly closes a source that is partly read, and one never read.
func TestCloseEarly(t *testing.T) {
	for name, data := range testFiles(t) {
		setBandRows(t, 16)
		dir := t.TempDir()
		env := pipeline.NewEnv(64<<20, dir)
		if err := env.Budget.Reserve(57<<20, "test"); err != nil {
			t.Fatal(err)
		}
		for _, strips := range []int{0, 1, 2} {
			src, err := Open(bytes.NewReader(data), int64(len(data)), env)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < strips; i++ {
				src.Next()
			}
			if err := src.Close(); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			if _, err := src.Next(); err == nil {
				t.Errorf("%s: Next after Close returned a strip", name)
			}
			if used := env.Budget.Used(); used != 57<<20 {
				t.Errorf("%s: %d bytes reserved after Close", name, used-57<<20)
			}
			if names := tempFiles(t, dir); len(names) != 0 {
				t.Errorf("%s: temporary files left behind: %v", name, names)
			}
		}
	}
}

// TestBigFiles measures real large files. It is skipped unless
// WEBPSTREAM_BIG_DIR names a directory with lossy.webp and lossless.webp.
func TestBigFiles(t *testing.T) {
	dir := os.Getenv("WEBPSTREAM_BIG_DIR")
	if dir == "" {
		t.Skip("WEBPSTREAM_BIG_DIR is not set")
	}
	for _, name := range []string{"lossy.webp", "lossless.webp"} {
		t.Run(name, func(t *testing.T) {
			f, err := os.Open(filepath.Join(dir, name))
			if err != nil {
				t.Skip(err)
			}
			defer f.Close()
			st, err := f.Stat()
			if err != nil {
				t.Fatal(err)
			}

			// Pass 1: time and memory, discarding the strips.
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			env := pipeline.NewEnv(16<<20, t.TempDir())
			start := time.Now()
			src, err := Open(f, st.Size(), env)
			if err != nil {
				t.Fatal(err)
			}
			strips := 0
			for {
				if _, err := src.Next(); err != nil {
					break
				}
				strips++
			}
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			src.Close()
			t.Logf("Go heap: %.2f MB allocated in total, %.2f MB in use at the end",
				float64(after.TotalAlloc-before.TotalAlloc)/(1<<20), float64(after.HeapInuse)/(1<<20))
			t.Logf("webpstream: %v, %d strips, %v, budget peak %.2f MB",
				src.Bounds().Size(), strips, elapsed.Round(time.Millisecond), float64(env.Budget.Peak())/(1<<20))

			// Pass 2: the reference, and a pixel comparison.
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			start = time.Now()
			want, err := webp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("x/image/webp: %v", time.Since(start).Round(time.Millisecond))
			env = pipeline.NewEnv(16<<20, t.TempDir())
			src, err = Open(f, st.Size(), env)
			if err != nil {
				t.Fatal(err)
			}
			defer src.Close()
			for {
				m, err := src.Next()
				if err != nil {
					break
				}
				b := m.Bounds()
				sub := want.(interface {
					SubImage(image.Rectangle) image.Image
				}).SubImage(b)
				if d := diff(m, sub); d != "" {
					t.Fatalf("strip %v: %s", b, d)
				}
			}
		})
	}
}
