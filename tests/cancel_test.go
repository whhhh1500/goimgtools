package tests

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/inspect"
	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// lastStrip is a source that calls end when its last strip has been read.
type lastStrip struct {
	pipeline.Source
	end func()
}

func (l lastStrip) Next() (image.Image, error) {
	m, err := l.Source.Next()
	if err == io.EOF {
		l.end()
	}
	return m, err
}

func (l lastStrip) Env() *pipeline.Env { return pipeline.EnvOf(l.Source) }
func (l lastStrip) Opaque() bool       { return pipeline.IsOpaque(l.Source) }

func endAtLastStrip(m *Image, end func()) *Image {
	return m.Pipe(OperationFunc(func(src pipeline.Source) (pipeline.Source, error) { return lastStrip{src, end}, nil }))
}

// TestCancelAfterReading: cancelled when every pixel has been read, a run
// that still has most of its work before it (an encoder that keeps the
// image) ends too, with the context's own error, and leaves nothing behind.
func TestCancelAfterReading(t *testing.T) {
	images := testutil.Images(700, 500)
	opaque, alpha := pngBytes(t, images["rgba-opaque"]), pngBytes(t, images["nrgba"])
	small := pngBytes(t, testutil.Images(160, 120)["rgba-opaque"])
	for _, c := range []struct {
		name string
		in   []byte
		to   func(m *Image) *Image
	}{
		{"webp", opaque, func(m *Image) *Image { return m.WebP() }},
		{"webp effort 1", opaque, func(m *Image) *Image { return m.WebP(WebPOptions{Effort: 1}) }},
		{"webp alpha", alpha, func(m *Image) *Image { return m.WebP() }},
		{"webp lossless", opaque, func(m *Image) *Image { return m.WebP(WebPOptions{Lossless: true}) }},
		{"gif", opaque, func(m *Image) *Image { return m.GIF() }},
		{"png colours", opaque, func(m *Image) *Image { return m.PNG(PNGOptions{Colors: 64}) }},
		{"png 10", small, func(m *Image) *Image { return m.PNG(PNGOptions{CompressionLevel: 10}) }},
		{"jpeg progressive", opaque, func(m *Image) *Image { return m.Flatten(color.White).JPEG(JPEGOptions{Progressive: true}) }},
		{"ico", opaque, func(m *Image) *Image { return m.ICO(ICOOptions{Sizes: []int{16, 256}}) }},
		{"icns", opaque, func(m *Image) *Image { return m.ICNS() }},
		{"size limit", opaque, func(m *Image) *Image { return m.JPEG().MaxFileSize(20 << 10) }},
		{"likeness", opaque, func(m *Image) *Image { return m.JPEG().MinSSIM(0.95) }},
	} {
		for _, threads := range []int{1, 4} {
			for _, limit := range []int64{0, 12 << 20} { // working storage in memory, and in files
				if limit != 0 && c.name == "png 10" {
					continue // needs more
				}
				tmp, out := t.TempDir(), t.TempDir()
				ctx, cancel := context.WithCancel(context.Background())
				m := endAtLastStrip(FromBytes(c.in), cancel).Threads(threads).TempDir(tmp).WithContext(ctx)
				if limit != 0 {
					m.MemoryLimit(limit)
				}
				if err := c.to(m).ToFile(filepath.Join(out, "out")); err != context.Canceled {
					t.Errorf("%s, %d threads, limit %d: %v", c.name, threads, limit, err)
				}
				cancel()
				for _, dir := range []string{tmp, out} {
					if left, _ := os.ReadDir(dir); len(left) != 0 {
						t.Errorf("%s, %d threads, limit %d: left %v", c.name, threads, limit, left)
					}
				}
			}
		}
	}
}

// TestCancelSpilledInput: an input copied into the working storage while
// the run is cancelled is not called a bad image.
func TestCancelSpilledInput(t *testing.T) {
	in, err := FromBytes(pngBytes(t, testutil.Images(700, 500)["rgba-opaque"])).JPEG(JPEGOptions{Progressive: true}).ToBytes()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, err = FromReader(&cancelAtEnd{bytes.NewReader(in), cancel}).WithContext(ctx).PNG().ToBytes()
	if err != context.Canceled {
		t.Errorf("got %v", err)
	}
	cancel()
}

// countedContext is cancelled when it has been asked n times.
type countedContext struct {
	context.Context
	left atomic.Int64
}

func (c *countedContext) Err() error {
	if c.left.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

// framesGIF is an animation of n noisy frames, each other than the last.
func framesGIF(t *testing.T, w, h, n int) []byte {
	g := &gif.GIF{}
	rnd := rand.New(rand.NewSource(1))
	for range n {
		m := image.NewPaletted(image.Rect(0, 0, w, h), palette.Plan9)
		for i := range m.Pix {
			m.Pix[i] = uint8(rnd.Intn(256))
		}
		g.Image, g.Delay = append(g.Image, m), append(g.Delay, 10)
	}
	return encodeAll(t, g)
}

// TestCancelDecodingSpill: a decoder that fails because the run is
// cancelled while it reads the copied input is not taken for one that
// found a bad image, whatever it makes of the error.
func TestCancelDecodingSpill(t *testing.T) {
	png := FromBytes(pngBytes(t, testutil.Images(200, 150)["rgba-opaque"]))
	inputs := map[string][]byte{"gif": framesGIF(t, 200, 150, 3)}
	for name, m := range map[string]*Image{"ico": png.Clone().ICO(), "icns": png.Clone().ICNS(), "tga": png.Clone().TGA(), "pnm": png.Clone().PNM()} {
		b, err := m.ToBytes()
		if err != nil {
			t.Fatal(name, err)
		}
		inputs[name] = b
	}
	for name, in := range inputs {
		for n := range 60 {
			ctx := &countedContext{Context: context.Background()}
			ctx.left.Store(int64(n))
			m := FromReader(io.MultiReader(bytes.NewReader(in))).WithContext(ctx).GIF()
			if name == "gif" {
				m.Animated()
			}
			if _, err := m.ToBytes(); err != nil && err != context.Canceled {
				t.Errorf("%s, asked %d times: %v", name, n, err)
			}
		}
	}
}

// TestCancelAnimation: an animation cancelled at any point leaves no
// temporary file.
func TestCancelAnimation(t *testing.T) {
	in := framesGIF(t, 640, 480, 3)
	for name, to := range map[string]func(m *Image) *Image{
		"png":  func(m *Image) *Image { return m.PNG(PNGOptions{CompressionLevel: 1}) },
		"gif":  func(m *Image) *Image { return m.GIF() },
		"webp": func(m *Image) *Image { return m.WebP(WebPOptions{Effort: 1}) },
	} {
		run := func(n int64) (left int64) {
			tmp := t.TempDir()
			ctx := &countedContext{Context: context.Background()}
			ctx.left.Store(n)
			err := to(FromBytes(in).Animated().Threads(1).TempDir(tmp).MemoryLimit(4 << 20).WithContext(ctx)).ToWriter(io.Discard)
			if err != nil && err != context.Canceled {
				t.Errorf("%s, asked %d times: %v", name, n, err)
			}
			if files, _ := os.ReadDir(tmp); len(files) != 0 {
				t.Errorf("%s, asked %d times: left %d files", name, n, len(files))
			}
			return ctx.left.Load()
		}
		const many = 1 << 40
		asked := many - run(many)
		for i := range int64(24) {
			run(asked * i / 24)
		}
	}
}

// TestCancelReadWatermark: the search for a mark ends with the context.
func TestCancelReadWatermark(t *testing.T) {
	for _, threads := range []int{1, 4} {
		marked, err := FromBytes(pngBytes(t, testutil.Images(700, 500)["rgba-opaque"])).
			InvisibleWatermark([]byte("id"), InvisibleWatermarkOptions{Key: "k"}).PNG().ToBytes()
		if err != nil {
			t.Fatal(err)
		}
		if b, ok, err := inspect.ReadWatermark(FromBytes(marked).Threads(threads).WithContext(context.Background()), "k"); string(b) != "id" || !ok || err != nil {
			t.Fatalf("not cancelled: %q %v %v", b, ok, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		_, ok, err := inspect.ReadWatermark(endAtLastStrip(FromBytes(marked), cancel).Threads(threads).WithContext(ctx), "k")
		if ok || !errors.Is(err, context.Canceled) {
			t.Errorf("%d threads: %v %v", threads, ok, err)
		}
		cancel()
	}
}

// TestCancelAnyTime: whenever a run is cancelled, it ends with the
// context's error or with the whole result, and its helpers end with it.
func TestCancelAnyTime(t *testing.T) {
	in := pngBytes(t, testutil.Images(700, 500)["nrgba"])
	before := runtime.NumGoroutine()
	for i := range 40 {
		tmp := t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i)*2*time.Millisecond)
		m := FromBytes(in).Rotate(90).Threads(1 + i%4).TempDir(tmp).MemoryLimit(12 << 20).WithContext(ctx)
		if i%2 == 0 {
			m.WebP()
		} else {
			m.GIF()
		}
		if _, err := m.ToBytes(); err != nil && err != context.DeadlineExceeded {
			t.Errorf("after %d: %v", i, err)
		}
		cancel()
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("after %d: left %v", i, left)
		}
	}
	for i := 0; runtime.NumGoroutine() > before && i < 100; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before {
		t.Errorf("%d goroutines, %d before", n, before)
	}
}
