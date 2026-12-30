package textsrc

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestSingleLine: a line painted from its glyphs' coverage has the pixels
// it has drawn in a window (windowless off), with every effect.
func TestSingleLine(t *testing.T) {
	defer func() { windowless = true }()
	half, red := color.NRGBA{250, 200, 30, 140}, color.NRGBA{200, 20, 10, 90}
	for i, c := range []struct {
		text string
		o    Options
		win  bool // drawn in a window all the same
	}{
		{"Copyright 2026", Options{Size: 90, Color: half}, false},
		{"fjord AVAVA .,;", Options{Size: 41.5, Color: half, Background: color.NRGBA{10, 200, 90, 255}, Padding: 7}, false},
		{"fjord", Options{Size: 41.5, Color: half, Background: color.NRGBA{10, 200, 90, 80}, Width: 700, Align: AlignRight}, false},
		{"Outline", Options{Size: 70, Color: half, StrokeWidth: 3.5, StrokeColor: red}, false},
		{"Shadow", Options{Size: 70, Color: half, ShadowColor: red, ShadowX: 5, ShadowY: -9, ShadowBlur: 4}, false},
		{"Shadow", Options{Size: 70, Color: half, ShadowColor: red, ShadowX: -30, ShadowY: 40}, false},
		{"Both", Options{Size: 70, Color: half, ShadowColor: red, ShadowX: 3, ShadowY: 4, ShadowBlur: 6, StrokeWidth: 2, StrokeColor: color.Black, Padding: 3}, false},
		{"Both", Options{Size: 70, Color: half, ShadowColor: red, ShadowX: 3, ShadowY: 4, StrokeWidth: 2}, false},
		{"مرحبا بالعالم", Options{Size: 60, Color: half}, false},
		{"Two\nlines", Options{Size: 40, Color: half, StrokeWidth: 4}, true},
		{"Grey", Options{Size: 40, Background: color.White}, true},
		{"i", Options{Size: 3, Color: half}, false},
	} {
		draw := func(way bool) (image.Image, bool) {
			windowless = way
			env := pipeline.NewEnv(0, "")
			s, err := New(c.text, c.o, env)
			if err != nil {
				t.Fatalf("%d: %v", i, err)
			}
			one := s.(*source).one != nil
			m, err := pipeline.Collect(s)
			if err != nil {
				t.Fatalf("%d: %v", i, err)
			}
			s.Close()
			if n := env.Budget.Used(); n != 0 {
				t.Errorf("%d: %d bytes of the budget not given back", i, n)
			}
			return m, one
		}
		want, one := draw(false)
		if one {
			t.Fatalf("%d: windowless though turned off", i)
		}
		got, one := draw(true)
		if one == c.win {
			t.Errorf("%d: painted without a window: %v", i, one)
		}
		if got.Bounds() != want.Bounds() {
			t.Fatalf("%d: %v, want %v", i, got.Bounds(), want.Bounds())
		}
		if g, ok := got.(*image.RGBA); ok && !bytes.Equal(g.Pix, want.(*image.RGBA).Pix) {
			t.Errorf("%d: other pixels", i)
		}
	}
}

// TestSingleLineLimit: a line whose glyphs the memory limit has no room for
// gives an error, and the memory back.
func TestSingleLineLimit(t *testing.T) {
	for limit := int64(200 << 10); limit < 3<<20; limit += 100 << 10 {
		env := pipeline.NewEnv(limit, "")
		s, err := New("Copyright", Options{Size: 150, ShadowColor: color.Black, ShadowBlur: 3, StrokeWidth: 2}, env)
		if err == nil {
			_, err = pipeline.Collect(s)
			s.Close()
			if err != nil {
				t.Errorf("limit %d: %v only once drawing", limit, err)
			}
		}
		if n := env.Budget.Used(); n != 0 {
			t.Errorf("limit %d: %d bytes not given back", limit, n)
		}
	}
}
