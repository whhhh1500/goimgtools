package vp8lenc

import (
	"bytes"
	"image"
	"math/rand"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestStore: buffers handed out never overlap and come cleared, whatever
// order they come back in, and once all are back every block is one part
// again.
func TestStore(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var s store
	type out struct {
		p  []uint32
		id uint32
	}
	var held []out
	check := func(o out) {
		for _, v := range o.p {
			if v != o.id {
				t.Fatalf("buffer %d of %d elements has %d in it", o.id, len(o.p), v)
			}
		}
	}
	for id := uint32(1); id < 4000; id++ {
		switch k := r.Intn(9); {
		case k < 4 && len(held) < 12:
			n := storeLeast + r.Intn(9000)
			if r.Intn(5) == 0 {
				s.ensure(3 * n)
			}
			p := s.get(n)
			if len(p) != n || cap(p) != n {
				t.Fatalf("get(%d): length %d, capacity %d", n, len(p), cap(p))
			}
			check(out{p, 0})
			for i := range p {
				p[i] = id
			}
			held = append(held, out{p, id})
		case len(held) > 0:
			i := r.Intn(len(held))
			check(held[i])
			if k == 4 {
				p := s.grow(held[i].p, len(held[i].p)+5000)
				check(out{p[:len(held[i].p)], held[i].id})
				check(out{p[len(held[i].p):], 0})
				for j := range p {
					p[j] = held[i].id
				}
				held[i].p = p
				continue
			}
			s.put(held[i].p)
			held = append(held[:i], held[i+1:]...)
		}
	}
	for _, o := range held {
		check(o)
		s.put(o.p)
	}
	s.put(make([]uint32, 5000), nil) // not from here
	for i, b := range s.blocks {
		if len(b.free) != 1 || b.free[0] != (span{0, len(b.mem)}) {
			t.Errorf("block %d of %d elements: free %v", i, len(b.mem), b.free)
		}
	}
	bs := getAs[uint8](&s, 4*storeLeast+3)
	ws := getAs[uint16](&s, 2*storeLeast+1)
	es := getAs[matchEnd](&s, storeLeast)
	for i := range es {
		es[i] = matchEnd{-1, -1, true}
	}
	for _, v := range bs {
		if v != 0 {
			t.Fatal("bytes overlap")
		}
	}
	for _, v := range ws {
		if v != 0 {
			t.Fatal("words overlap")
		}
	}
	putAs(&s, bs)
	putAs(&s, ws)
	putAs(&s, es)
	for i, b := range s.blocks {
		if len(b.free) != 1 {
			t.Errorf("block %d: free %v", i, b.free)
		}
	}
	s.trim()
	s.trim()
	if len(s.blocks) != 0 {
		t.Errorf("%d blocks left that nothing used", len(s.blocks))
	}
}

// trialImages are images the trial of the variants (race.try) ends in every
// way for: at the end of the image, with some dropped, and with none, as
// what one coded is too little to judge by, when those that gave their
// memory back run again.
func trialImages() map[string]image.Image {
	r := rand.New(rand.NewSource(3))
	make := func(w, h int, f func(x, y int) (r, g, b uint8)) image.Image {
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				i := m.PixOffset(x, y)
				m.Pix[i], m.Pix[i+1], m.Pix[i+2] = f(x, y)
				m.Pix[i+3] = 255
			}
		}
		return m
	}
	photo := func(x, y int) (uint8, uint8, uint8) {
		n := r.Intn(9)
		return uint8(x/3 + n), uint8(y/3 + n), uint8((x+y)/5 + r.Intn(9))
	}
	green := func(n, levels int) image.Image {
		return make(512, 550, func(x, y int) (uint8, uint8, uint8) {
			if y*512+x >= n && y < 530 {
				return 250, 250, 250
			}
			return uint8(x / 2), uint8(x/3 + y + r.Intn(levels)), uint8(x/5 + 2*y)
		})
	}
	drawing := image.NewNRGBA(image.Rect(0, 0, 1024, 300))
	for i := range drawing.Pix {
		drawing.Pix[i] = 255
	}
	for range 1500 {
		x0, y0, w, h, c := r.Intn(1024), r.Intn(300), r.Intn(60), r.Intn(12), r.Intn(200)
		for y := y0; y <= min(299, y0+h); y++ {
			for x := x0; x <= min(1023, x0+w); x++ {
				if r.Intn(8) > 0 {
					copy(drawing.Pix[drawing.PixOffset(x, y):], []uint8{uint8(c * 37), uint8(c * 91), uint8(c)})
				}
			}
		}
	}
	tile := [1 << 10]uint8{}
	for i := range tile {
		tile[i] = uint8(r.Intn(256))
	}
	return map[string]image.Image{
		"photo of 120000 pixels": make(400, 300, photo),
		"photo of 262144 pixels": make(512, 512, photo),
		"photo":                  make(600, 460, photo),
		// Rows that fill the buffer a tokenizer starts with to the last
		// pixel (see tokenizer.push), and variants that outgrow it.
		"drawing of 1024": drawing,
		"repeats": make(600, 460, func(x, y int) (uint8, uint8, uint8) {
			i := (x%64 + y%16*64) % len(tile)
			return tile[i], tile[(i+7)%len(tile)], tile[(i*3)%len(tile)]
		}),
		"blank, then photo": make(640, 440, func(x, y int) (uint8, uint8, uint8) {
			if y < 405 { // the 257th colour comes just before the first comparison
				return 250, 250, 250
			}
			return photo(x, y)
		}),
		// Subtract green makes these larger, so that the first variant
		// codes enough to judge by and the third does not; the second,
		// much larger still, has stored some of its tokens.
		"noise in green, then blank": green(6000, 6),
		"more of it":                 green(10500, 2),
	}
}

// TestTrial: the variants tried one after the other over the start of the
// image, with windows that grow, leave the file they leave side by side with
// whole windows from the start, in one encoding after
// another with the same Keep too.
func TestTrial(t *testing.T) {
	again, stored := 0, 0
	testRerun = func(f *frontend) {
		again++
		if f.tokens.Size() > 0 {
			stored++
		}
	}
	defer func() { testRerun, testSideBySide = nil, false }()
	defer func(n int) { tokenizerStart = n }(tokenizerStart)
	start := tokenizerStart
	keep := new(Keep)
	for name, m := range trialImages() {
		for _, o := range []Options{{}, {Effort: 1}, {NearLossless: 2}} {
			testSideBySide, tokenizerStart = true, 1<<30
			want := encodeBytes(t, testutil.Chopped(m, 16), &o)
			testSideBySide, tokenizerStart = false, start
			checkSame := func(what string, helpers int, keep *Keep) {
				t.Helper()
				env := pipeline.NewEnv(0, t.TempDir())
				env.SetHelpers(helpers)
				p := o
				p.Keep = keep
				if got := encodeBytes(t, testutil.ChoppedEnv(m, 11, env), &p); !bytes.Equal(got, want) {
					t.Errorf("%s, %+v, %s: another file", name, o, what)
				}
				if env.Budget.Used() != 0 {
					t.Errorf("%s, %+v, %s: %d bytes reserved", name, o, what, env.Budget.Used())
				}
				leftovers(t, env.TempDir)
			}
			checkSame("alone", 0, nil)
			checkSame("3 helpers, memory kept", 3, keep)
			if o.NearLossless == 0 {
				checkFile(t, name, want, m)
			}
		}
	}
	if again == 0 || stored == 0 {
		t.Errorf("%d variants ran again, %d with tokens stored", again, stored)
	}
	for i, b := range keep.s.blocks {
		if len(b.free) != 1 || b.free[0] != (span{0, len(b.mem)}) {
			t.Errorf("block %d of %d elements was not given back whole: %v", i, len(b.mem), b.free)
		}
	}
}
