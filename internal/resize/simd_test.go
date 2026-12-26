package resize

import (
	"bytes"
	"image"
	"math/rand/v2"
	"reflect"
	"testing"
	"unsafe"

	"golang.org/x/image/draw"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestVipsSIMD: libvips' reduce with AVX2 gives what the Go code gives,
// for every kernel, down and across, by ratios from barely below 1 to 20
// (box shrinks before), with transparency and without, widths below a
// chunk and odd ones.
func TestVipsSIMD(t *testing.T) {
	if !useSIMD {
		t.Skip("no SIMD")
	}
	rng := rand.New(rand.NewPCG(13, 14))
	imgs := testutil.Images(203, 151)
	run := func(m image.Image, hs, vs float64, k VipsKernel, simd bool) []byte {
		t.Helper()
		useSIMD = simd
		defer func() { useSIMD = true }()
		src, err := Vips(testutil.Chopped(m, 7), hs, vs, k)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pipeline.Collect(src)
		if err != nil {
			t.Fatal(err)
		}
		switch g := got.(type) {
		case *image.NRGBA:
			return g.Pix
		case *image.Gray:
			return g.Pix
		}
		t.Fatalf("%T", got)
		return nil
	}
	for i := range 300 {
		names := []string{"rgba", "nrgba", "gray", "rgba-opaque"}
		m := imgs[names[i%len(names)]]
		hs := 1 + rng.Float64()*[]float64{0.2, 2, 8, 19}[rng.IntN(4)]
		vs := 1 + rng.Float64()*[]float64{0.2, 2, 8, 19}[rng.IntN(4)]
		if i%7 == 0 {
			hs = 1
		}
		k := VipsKernel{Kind: []int{VipsLanczos3, VipsCubic, VipsLinear, VipsMitchell, VipsLanczos2, VipsMKS2013, VipsMKS2021}[rng.IntN(7)]}
		want, got := run(m, hs, vs, k, false), run(m, hs, vs, k, true)
		if !bytes.Equal(got, want) {
			t.Fatalf("%d: %s by %v, %v with %+v differs", i, names[i%len(names)], hs, vs, k)
		}
	}
}

// TestScaleSIMDLayout: the assembly passes read source and contrib at these
// offsets.
func TestScaleSIMDLayout(t *testing.T) {
	if !useSIMD {
		t.Skip("no SIMD")
	}
	var s source
	var c contrib
	if unsafe.Sizeof(s) != 24 || unsafe.Offsetof(s.j) != 4 || unsafe.Offsetof(s.invTotalWeightFFFF) != 16 ||
		unsafe.Sizeof(c) != 16 || unsafe.Offsetof(c.weight) != 8 {
		t.Fatal("source or contrib laid out differently")
	}
}

// TestScaleSIMD: the default scaler with the SIMD passes gives what it
// gives with the Go code, to the bit, for every kind of strip, shrinking
// and enlarging, with and without helpers, in linear light too.
func TestScaleSIMD(t *testing.T) {
	if !useSIMD {
		t.Skip("no SIMD")
	}
	defer func(v bool) { useSIMD, useRowSIMD = true, v }(useRowSIMD)
	rows := useRowSIMD
	for name, m := range testutil.Images(97, 61) {
		for _, sz := range [][2]int{{40, 25}, {150, 90}, {97, 30}, {13, 200}} {
			for _, helpers := range []int{0, 3} {
				for _, linear := range []bool{false, true} {
					var outs [2]image.Image
					for k, simd := range []bool{false, true} {
						useSIMD, useRowSIMD = simd, simd && rows
						env := pipeline.NewEnv(0, "")
						env.SetHelpers(helpers)
						src := testutil.ChoppedEnv(m, 7, env)
						var sc pipeline.Source
						var err error
						if linear {
							sc, err = ScaleLinear(src, sz[0], sz[1], draw.CatmullRom, float64(m.Bounds().Dx()), float64(m.Bounds().Dy()))
						} else {
							sc, err = Scale(src, sz[0], sz[1], draw.CatmullRom)
						}
						if err != nil {
							t.Fatal(err)
						}
						if outs[k], err = pipeline.Collect(sc); err != nil {
							t.Fatal(err)
						}
					}
					if !reflect.DeepEqual(outs[0], outs[1]) {
						t.Errorf("%s to %v, %d helpers, linear %v: SIMD differs", name, sz, helpers, linear)
					}
				}
			}
		}
	}
}

// TestPillowSIMD: Pillow's resize gives the same pixels with SIMD as
// without, for every filter, up and down, with transparency and without.
func TestPillowSIMD(t *testing.T) {
	if !useRowSIMD {
		t.Skip("no SIMD")
	}
	defer func() { useRowSIMD = true }()
	for name, m := range testutil.Images(97, 61) {
		for _, f := range []PillowFilter{PillowBox, PillowBilinear, PillowHamming, PillowBicubic, PillowLanczos} {
			for _, sz := range [][2]int{{40, 25}, {150, 90}, {97, 30}, {13, 200}, {3, 3}, {1, 1}, {30, 61}} {
				var outs [2]image.Image
				for k, simd := range []bool{false, true} {
					useRowSIMD = simd
					sc, err := Pillow(testutil.Chopped(m, 7), sz[0], sz[1], f, PillowOptions{})
					if err != nil {
						t.Fatal(err)
					}
					if outs[k], err = pipeline.Collect(sc); err != nil {
						t.Fatal(err)
					}
				}
				if !reflect.DeepEqual(outs[0], outs[1]) {
					t.Errorf("%s to %v: SIMD differs", name, sz)
				}
			}
		}
	}
}

// TestReadRowNRGBA: every colour with every alpha, and rows of any width.
func TestReadRowNRGBA(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for a := range 256 {
		for p := range 256 {
			copy(m.Pix[m.PixOffset(p, a):], []uint8{uint8(p), uint8(255 - p), uint8(p ^ 0x55), uint8(a)})
		}
	}
	for y := range 256 {
		w := 256 - y%9
		out := make([][4]float64, w)
		readRow(m.SubImage(image.Rect(0, 0, w, 256)), y, out)
		for x := range w {
			c := m.NRGBAAt(x, y)
			r, g, b, a := c.RGBA()
			if want := [4]float64{float64(r), float64(g), float64(b), float64(a)}; out[x] != want {
				t.Fatalf("%v: %v, want %v", c, out[x], want)
			}
		}
	}
}
