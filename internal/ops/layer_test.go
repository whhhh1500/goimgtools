package ops

import (
	"bytes"
	"errors"
	"image"
	"path/filepath"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// rgbaOf collects src as RGBA bytes.
func rgbaOf(t *testing.T, src pipeline.Source) *image.RGBA {
	t.Helper()
	m, err := pipeline.Collect(src)
	if err != nil {
		t.Fatal(err)
	}
	src.Close()
	r, ok := m.(*image.RGBA)
	if !ok {
		t.Fatalf("result is %T", m)
	}
	return r
}

// TestLayers draws overlays the way Composite does now (streamed, turned a
// run of rows at a time, collected for tiles, faded where they are drawn)
// and the way it did, with the whole overlay in memory and Fade and
// RotateOverlay making copies, and wants the same bytes.
func TestLayers(t *testing.T) {
	for _, pb := range []int{pieceBytes, 1, 200} { // also a row or two at a time
		t.Run("", func(t *testing.T) {
			defer func(v int) { pieceBytes = v }(pieceBytes)
			pieceBytes = pb
			testLayers(t)
		})
	}
}

func testLayers(t *testing.T) {
	bases := testutil.Images(57, 41)
	tops := testutil.Images(23, 17)
	modes := []int{BlendOver, BlendMultiply, BlendClear, BlendDestIn, BlendXor}
	places := []image.Point{{5, 6}, {-9, -7}, {45, 30}, {-30, 2}, {0, 60}} // inside, over edges, outside
	n := 0
	for _, baseName := range []string{"rgba", "ycbcr420", "nrgba64"} {
		base := bases[baseName]
		for topName, top := range tops {
			for _, mode := range modes {
				for _, opacity := range []float64{0, 0.37, 1} {
					for i, at := range places {
						rows := []int{1, 7, 500}[(n+i)%3]
						trows := []int{1, 5, 500}[(n/3+i)%3]
						n++
						dir := t.TempDir()
						env := pipeline.NewEnv(0, dir)
						env.SetHelpers(n % 4) // the turned rows shared out, or not
						name := func() string {
							return baseName + "/" + topName + " mode " + string(rune('A'+mode)) + " at " + at.String()
						}
						// As it was.
						whole, err := pipeline.Collect(testutil.Chopped(top, trows))
						if err != nil {
							t.Fatal(err)
						}
						var m image.Image = whole
						if opacity != 0 && opacity != 1 {
							m = Fade(m, opacity)
						}
						old, err := Overlay(testutil.ChoppedEnv(base, rows, env), m, at.X, at.Y, mode)
						if err != nil {
							t.Fatal(err)
						}
						want := rgbaOf(t, old)
						// Streamed.
						l := StreamLayer(testutil.ChoppedEnv(top, trows, env), nil, opacity, mode)
						src, err := OverlayLayer(testutil.ChoppedEnv(base, rows, env), l, at.X, at.Y, mode)
						if err != nil {
							t.Fatal(err)
						}
						if got := rgbaOf(t, src); !bytes.Equal(got.Pix, want.Pix) {
							t.Fatalf("%s opacity %v: streamed differs", name(), opacity)
						}
						// Repeated.
						oldT, err := OverlayTiled(testutil.ChoppedEnv(base, rows, env), m, at.X, at.Y, 3, -2, mode)
						if err != nil {
							t.Fatal(err)
						}
						wantT := rgbaOf(t, oldT)
						cl, err := CollectLayer(testutil.ChoppedEnv(top, trows, env), nil, opacity, mode)
						if err != nil {
							t.Fatal(err)
						}
						src, err = OverlayLayerTiled(testutil.ChoppedEnv(base, rows, env), cl, at.X, at.Y, 3, -2, mode)
						if err != nil {
							t.Fatal(err)
						}
						if got := rgbaOf(t, src); !bytes.Equal(got.Pix, wantT.Pix) {
							t.Fatalf("%s opacity %v: tiled differs", name(), opacity)
						}
						// Turned, alone and repeated.
						for _, deg := range []float64{30, -137.5, 90} {
							px, py, cx, cy := 4.25, 11.0, float64(at.X)+7.5, float64(at.Y)+3
							turned, x, y := RotateOverlay(whole, deg, px, py, cx, cy)
							var tm image.Image = turned
							if opacity != 0 && opacity != 1 {
								tm = Fade(turned, opacity)
							}
							old, err := Overlay(testutil.ChoppedEnv(base, rows, env), tm, x, y, mode)
							if err != nil {
								t.Fatal(err)
							}
							want := rgbaOf(t, old)
							tl, lx, ly, err := TurnedLayer(testutil.ChoppedEnv(top, trows, env), nil, deg, px, py, cx, cy, opacity, mode, false)
							if err != nil {
								t.Fatal(err)
							}
							if lx != x || ly != y || tl.Bounds() != turned.Bounds() {
								t.Fatalf("%s %v°: placed at %d,%d %v, want %d,%d %v", name(), deg, lx, ly, tl.Bounds(), x, y, turned.Bounds())
							}
							src, err := OverlayLayer(testutil.ChoppedEnv(base, rows, env), tl, lx, ly, mode)
							if err != nil {
								t.Fatal(err)
							}
							if got := rgbaOf(t, src); !bytes.Equal(got.Pix, want.Pix) {
								t.Fatalf("%s opacity %v %v°: turned differs", name(), opacity, deg)
							}
							oldT, err := OverlayTiled(testutil.ChoppedEnv(base, rows, env), tm, x, y, 2, 1, mode)
							if err != nil {
								t.Fatal(err)
							}
							wantT := rgbaOf(t, oldT)
							tl, lx, ly, err = TurnedLayer(testutil.ChoppedEnv(top, trows, env), nil, deg, px, py, cx, cy, opacity, mode, true)
							if err != nil {
								t.Fatal(err)
							}
							src, err = OverlayLayerTiled(testutil.ChoppedEnv(base, rows, env), tl, lx, ly, 2, 1, mode)
							if err != nil {
								t.Fatal(err)
							}
							if got := rgbaOf(t, src); !bytes.Equal(got.Pix, wantT.Pix) {
								t.Fatalf("%s opacity %v %v°: turned tiles differ", name(), opacity, deg)
							}
						}
						if env.Budget.Used() != 0 {
							t.Fatalf("%s: %d bytes still reserved", name(), env.Budget.Used())
						}
						if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 0 {
							t.Fatalf("%s: %d temporary files left", name(), len(left))
						}
					}
				}
			}
		}
	}
}

// lyingSource reports bounds its strips do not match.
type lyingSource struct {
	pipeline.Source
	b image.Rectangle
}

func (l *lyingSource) Bounds() image.Rectangle { return l.b }

// brokenSource fails after its first strip.
type brokenSource struct {
	pipeline.Source
	n int
}

var errBroken = errors.New("broken overlay")

func (b *brokenSource) Next() (image.Image, error) {
	if b.n++; b.n > 1 {
		return nil, errBroken
	}
	return b.Source.Next()
}

// TestLayerErrors: an overlay whose strips do not match its bounds, or
// that breaks, is an error and no panic, also where none of it shows, and
// what was reserved is given back.
func TestLayerErrors(t *testing.T) {
	base := testutil.Images(40, 30)["rgba"]
	top := testutil.Images(12, 9)["nrgba"]
	for _, b := range []image.Rectangle{image.Rect(0, 0, 12, 8), image.Rect(0, 0, 12, 10), image.Rect(0, 0, 11, 9)} {
		for _, at := range []image.Point{{3, 3}, {100, 100}} {
			for _, kind := range []string{"stream", "collect", "turn", "turn-tile"} {
				for _, broken := range []bool{false, true} {
					env := pipeline.NewEnv(0, t.TempDir())
					var top0 pipeline.Source = &lyingSource{testutil.ChoppedEnv(top, 4, env), b}
					if broken {
						top0 = &brokenSource{Source: testutil.ChoppedEnv(top, 4, env)}
					}
					func() {
						defer func() {
							if r := recover(); r != nil {
								t.Errorf("%s %v at %v broken %v: panic %v", kind, b, at, broken, r)
							}
						}()
						var (
							src pipeline.Source
							err error
						)
						switch kind {
						case "stream":
							src, err = OverlayLayer(testutil.ChoppedEnv(base, 7, env), StreamLayer(top0, nil, 0.5, BlendOver), at.X, at.Y, BlendOver)
						case "collect":
							var l Layer
							if l, err = CollectLayer(top0, nil, 0.5, BlendMultiply); err == nil {
								src, err = OverlayLayerTiled(testutil.ChoppedEnv(base, 7, env), l, at.X, at.Y, 0, 0, BlendMultiply)
							}
						default:
							var l Layer
							var x, y int
							if l, x, y, err = TurnedLayer(top0, nil, 20, 1, 1, float64(at.X), float64(at.Y), 0.5, BlendOver, kind == "turn-tile"); err == nil {
								if kind == "turn" {
									src, err = OverlayLayer(testutil.ChoppedEnv(base, 7, env), l, x, y, BlendOver)
								} else {
									src, err = OverlayLayerTiled(testutil.ChoppedEnv(base, 7, env), l, x, y, 0, 0, BlendOver)
								}
							}
						}
						if err == nil {
							_, err = pipeline.Collect(src)
							src.Close()
						}
						if err == nil && (broken || b != top.Bounds()) {
							t.Errorf("%s %v at %v broken %v: no error", kind, b, at, broken)
						}
						if broken && err != nil && !errors.Is(err, errBroken) {
							t.Errorf("%s at %v: %v, want the overlay's error", kind, at, err)
						}
					}()
					if env.Budget.Used() != 0 {
						t.Errorf("%s %v at %v broken %v: %d bytes still reserved", kind, b, at, broken, env.Budget.Used())
					}
				}
			}
		}
	}
}
