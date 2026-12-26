package tiffstream

import (
	"bytes"
	"errors"
	"image"
	"io"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestStripsOnHelpers: with helpers the strips are compressed on them, and
// the file is the same, byte for byte: an image of many strips, Deflate and
// LZW, with and without the predictor, 8- and 16-bit.
func TestStripsOnHelpers(t *testing.T) {
	m8 := image.NewNRGBA(image.Rect(0, 0, 700, 1100)) // about 3MB: 3 strips
	for i := range m8.Pix {
		m8.Pix[i] = uint8(i*7 + i/2800)
	}
	m16 := image.NewNRGBA64(image.Rect(0, 0, 300, 1300))
	for i := range m16.Pix {
		m16.Pix[i] = uint8(i*13 + i/1700)
	}
	for _, m := range []image.Image{m8, m16} {
		for _, o := range []Options{{Compression: Deflate}, {Compression: Deflate, Predictor: true}, {Compression: LZW}, {Compression: LZW, Predictor: true}} {
			var want []byte
			for _, helpers := range []int{0, 1, 3} {
				env := pipeline.NewEnv(0, t.TempDir())
				env.SetHelpers(helpers)
				var buf bytes.Buffer
				if err := Encode(&buf, testutil.ChoppedEnv(m, 64, env), &o); err != nil {
					t.Fatal(err)
				}
				if want == nil {
					want = buf.Bytes()
					continue
				}
				if !bytes.Equal(buf.Bytes(), want) {
					t.Errorf("%T %+v, %d helpers: another file", m, o, helpers)
				}
			}
		}
	}
}

// TestStripSlotsOptional: helpers never make a memory limit too small that
// is enough without them, and the file is the same.
func TestStripSlotsOptional(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 900, 1500)) // 5 strips
	for i := range m.Pix {
		m.Pix[i] = uint8(i*7 + i/3600)
	}
	for _, o := range []Options{{Compression: Deflate, Predictor: true}, {Compression: LZW, Predictor: true}} {
		var want []byte
		for _, limit := range []int64{1 << 20, 2 << 20, 3 << 20, 5 << 20, 8 << 20, 12 << 20, 0} {
			for _, helpers := range []int{0, 3, 7, 19} {
				env := pipeline.NewEnv(limit, t.TempDir())
				env.SetHelpers(helpers)
				var buf bytes.Buffer
				if err := Encode(&buf, testutil.ChoppedEnv(m, 64, env), &o); err != nil {
					t.Errorf("limit %d, %d helpers: %v", limit, helpers, err)
					continue
				}
				if want == nil {
					want = buf.Bytes()
				}
				if !bytes.Equal(buf.Bytes(), want) {
					t.Errorf("limit %d, %d helpers: another file", limit, helpers)
				}
				if u := env.Budget.Used(); u != 0 {
					t.Errorf("limit %d, %d helpers: %d bytes still reserved", limit, helpers, u)
				}
			}
		}
	}
}

// failsAfter gives the strips of a source up to n, then err.
type failsAfter struct {
	pipeline.Source
	n   int
	err error
}

func (f *failsAfter) Env() *pipeline.Env { return pipeline.EnvOf(f.Source) }

func (f *failsAfter) Next() (image.Image, error) {
	if f.n--; f.n < 0 {
		return nil, f.err
	}
	return f.Source.Next()
}

// TestStripSlotsAfterError: when the source or the writer fails, Encode
// returns once the strips being compressed are done, with every helper
// and all memory given back.
func TestStripSlotsAfterError(t *testing.T) {
	boom := errors.New("boom")
	m := image.NewNRGBA(image.Rect(0, 0, 900, 1500))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * i >> 9)
	}
	for range 20 {
		env := pipeline.NewEnv(0, t.TempDir())
		env.SetHelpers(3)
		src := &failsAfter{testutil.ChoppedEnv(m, 64, env), 20, boom}
		if err := Encode(io.Discard, src, &Options{Compression: Deflate}); !errors.Is(err, boom) {
			t.Fatalf("error %v", err)
		}
		if u := env.Budget.Used(); u != 0 {
			t.Fatalf("%d bytes still reserved", u)
		}
		var waits []func()
		hold := make(chan struct{})
		for i := range 3 {
			wait, ok := env.TryGo(func() { <-hold })
			if !ok {
				t.Fatalf("helper %d still busy", i)
			}
			waits = append(waits, wait)
		}
		close(hold)
		for _, wait := range waits {
			wait()
		}
	}
}
