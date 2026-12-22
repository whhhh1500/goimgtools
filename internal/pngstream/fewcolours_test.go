package pngstream

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// drawing is a w x h picture of exactly n colours in rectangles, as an icon
// or a diagram has; the last colour is met first at row late.
func drawing(w, h, n, late int, alpha, gray bool, seed uint64) *image.NRGBA {
	rng := rand.New(rand.NewPCG(seed, 9))
	seen := map[color.NRGBA]bool{}
	var cs []color.NRGBA
	for len(cs) < n {
		c := color.NRGBA{uint8(rng.Uint32()), uint8(rng.Uint32()), uint8(rng.Uint32()), 255}
		if gray {
			c.G, c.B = c.R, c.R
		}
		if alpha && len(cs)%3 == 0 {
			c.A = uint8(rng.Uint32())
		}
		if !seen[c] {
			seen[c] = true
			cs = append(cs, c)
		}
	}
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, cs[(x/5+y/7*3)%max(1, n-1)])
		}
	}
	for i, c := range cs[:n-1] { // every one of them somewhere
		m.SetNRGBA(i%w, i/w, c)
	}
	m.SetNRGBA(w/2, late, cs[n-1])
	return m
}

func colourType(b []byte) string { return fmt.Sprintf("%d/%d", b[25], b[24]) }

func encodeFew(t *testing.T, m image.Image, env *pipeline.Env, o Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, testutil.ChoppedEnv(m, 16, env), &o); err != nil {
		t.Fatal(err)
	}
	if env.Budget.Used() != 0 {
		t.Errorf("%d bytes of the budget kept", env.Budget.Used())
	}
	return buf.Bytes()
}

// TestReduce: an image of at most 256 colours is written in fewer bits a
// pixel with the same pixels, never larger than as it is; one of more, or
// below level 7, to the byte as without.
func TestReduce(t *testing.T) {
	for _, c := range []struct {
		n, late     int
		alpha, gray bool
		want        string // colour type and bits; "" for that without
	}{
		{2, 90, false, false, "3/1"}, {4, 0, true, false, "3/2"}, {16, 90, false, false, "3/4"}, {17, 119, true, false, "3/8"},
		{200, 60, false, true, "0/8"}, {12, 60, false, true, "3/4"}, {200, 60, true, true, "3/8"}, {256, 119, true, false, "3/8"},
		{257, 119, false, false, ""}, {257, 17, true, false, ""}, {257, 5, false, false, ""}, {300, 100, true, false, ""},
	} {
		t.Run(fmt.Sprint(c), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			src := drawing(200, 120, c.n, c.late, c.alpha, c.gray, uint64(c.n))
			premul := image.NewRGBA(src.Rect)
			for i := 0; i < len(src.Pix); i += 4 {
				p := color.RGBAModel.Convert(color.NRGBA{src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3]}).(color.RGBA)
				copy(premul.Pix[i:], []uint8{p.R, p.G, p.B, p.A})
			}
			for _, m := range []image.Image{src, premul} {
				for _, level := range []int{6, 7, 9, 10} {
					if level == 10 && (c.n != 17 || m != image.Image(src)) {
						continue // slow
					}
					name := fmt.Sprintf("%d colours at %d, alpha %v, gray %v, %T, level %d", c.n, c.late, c.alpha, c.gray, m, level)
					env := pipeline.NewEnv(0, dir)
					plain := encodeFew(t, m, env, Options{Level: level})
					got := encodeFew(t, m, env, Options{Level: level, Reduce: true})
					if level < 7 || c.want == "" {
						if !bytes.Equal(got, plain) {
							t.Errorf("%s: not the file without", name)
						}
						continue
					}
					if colourType(got) != c.want || len(got) >= len(plain) {
						t.Errorf("%s: colour type %s, want %s; %d bytes, without %d", name, colourType(got), c.want, len(got), len(plain))
					}
					a, err := png.Decode(bytes.NewReader(got))
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					b, err := png.Decode(bytes.NewReader(plain))
					if err != nil {
						t.Fatal(err)
					}
					for y := range 120 {
						for x := range 200 {
							// (Two colours alike but for an alpha of 0 differ.)
							if p, q := color.NRGBAModel.Convert(a.At(x, y)), color.NRGBAModel.Convert(b.At(x, y)); p != q {
								t.Fatalf("%s: pixel (%d,%d) %v, want %v", name, x, y, p, q)
							}
						}
					}
				}
			}
			if es, _ := os.ReadDir(dir); len(es) != 0 {
				t.Errorf("%d files left", len(es))
			}
		})
	}
}

// TestReduceFailing: a run that fails, wherever the writer does, gives back
// its memory and leaves no file, also while the rows kept until the 257th
// colour came are played back.
func TestReduceFailing(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []int{40, 300} {
		m := drawing(1500, 1200, n, 1199, false, false, 4)
		if n == 300 { // the last of them near the end
			few := drawing(1500, 1200, 40, 1199, false, false, 4)
			copy(few.Pix[1100*few.Stride:], m.Pix[:100*few.Stride])
			m = few
		}
		for _, room := range []int{0, 100, 1000, 3000} {
			env := pipeline.NewEnv(0, dir)
			env.SetHelpers(2)
			w := &fullWriter{room}
			if err := Encode(w, solid{testutil.ChoppedEnv(m, 16, env)}, &Options{Level: 7, Reduce: true}); err != errFull {
				t.Errorf("%d colours, room for %d: %v", n, room, err)
			}
			if env.Budget.Used() != 0 {
				t.Errorf("%d colours, room for %d: %d bytes of the budget kept", n, room, env.Budget.Used())
			}
		}
	}
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("%d files left", len(es))
	}
}

var errFull = errors.New("full")

// fullWriter takes n bytes.
type fullWriter struct{ n int }

func (w *fullWriter) Write(p []byte) (int, error) {
	if w.n -= len(p); w.n < 0 {
		return 0, errFull
	}
	return len(p), nil
}

// solid is a source that says it is opaque.
type solid struct{ pipeline.Source }

func (s solid) Opaque() bool       { return true }
func (s solid) Env() *pipeline.Env { return pipeline.EnvOf(s.Source) }

// TestReduceKeeps: a picture whose palette would take more than it saves is
// written as it is; a gray one with a profile (of RGB) not as gray; and
// neither the memory limit nor a missing place for temporary files makes an
// image fail that is written without.
func TestReduceKeeps(t *testing.T) {
	icon := drawing(16, 16, 100, 15, true, false, 1)
	env := pipeline.NewEnv(0, t.TempDir())
	plain, got := encodeFew(t, icon, env, Options{Level: 9}), encodeFew(t, icon, env, Options{Level: 9, Reduce: true})
	if len(got) > len(plain) {
		t.Errorf("an icon: %d bytes, without %d", len(got), len(plain))
	}
	gray := drawing(200, 120, 200, 60, false, true, 2)
	if b := encodeFew(t, gray, env, Options{Level: 7, Reduce: true, ICC: []byte("profile")}); b[25] != ctPaletted {
		t.Errorf("gray with a profile: colour type %d", b[25])
	}
	big := drawing(1500, 1200, 40, 1199, true, false, 3)
	want := encodeFew(t, big, env, Options{Level: 7, Reduce: true})
	missing := filepath.Join(t.TempDir(), "missing")
	var buf bytes.Buffer
	opaque := drawing(1500, 1200, 40, 1199, false, false, 3)
	for _, limit := range []int64{4 << 20, 8 << 20, 0} {
		e := pipeline.NewEnv(limit, missing)
		buf.Reset()
		if err := Encode(&buf, solid{testutil.ChoppedEnv(opaque, 16, e)}, &Options{Level: 7}); err != nil {
			t.Fatalf("limit %d, without: %v", limit, err)
		}
		n := buf.Len()
		buf.Reset()
		if err := Encode(&buf, solid{testutil.ChoppedEnv(opaque, 16, e)}, &Options{Level: 7, Reduce: true}); err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		if buf.Len() > n || e.Budget.Used() != 0 {
			t.Errorf("limit %d: %d bytes, without %d; %d of the budget kept", limit, buf.Len(), n, e.Budget.Used())
		}
	}
	helped := pipeline.NewEnv(0, t.TempDir())
	helped.SetHelpers(4)
	for _, m := range []image.Image{big, icon, gray} {
		if !bytes.Equal(encodeFew(t, m, helped, Options{Level: 8, Reduce: true}), encodeFew(t, m, env, Options{Level: 8, Reduce: true})) {
			t.Error("another file with helpers")
		}
	}
	for _, limit := range []int64{4 << 20, 256 << 20} {
		if b := encodeFew(t, big, pipeline.NewEnv(limit, t.TempDir()), Options{Level: 7, Reduce: true}); !bytes.Equal(b, want) {
			t.Errorf("limit %d: another file", limit)
		}
	}
}
