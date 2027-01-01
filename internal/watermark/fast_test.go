package watermark

import (
	"bytes"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
)

// fastNaive marks w x h NRGBA pixels a pixel at a time, as the fast mark is
// described: each window summed anew.
func fastNaive(m *FastMarker, src []uint8, w, h int) []uint8 {
	out := make([]uint8, len(src))
	chip := func(y, x int) float32 { return m.tile[mod(y, N)*N+mod(x, N)] }
	for y := range h {
		for x := range w {
			var s, s2, lo, hi int64
			for j := -2; j <= 2; j++ {
				for i := -2; i <= 2; i++ {
					p := src[4*(max(0, min(h-1, y+j))*w+max(0, min(w-1, x+i))):][:3]
					l := (38*int64(p[0]) + 75*int64(p[1]) + 15*int64(p[2]) + 8) / 16
					s, s2 = s+l, s2+l*l
					lo, hi = lo+int64(min(p[0], p[1], p[2])), hi+int64(max(p[0], p[1], p[2]))
				}
			}
			v := float32(25*s2-s*s) * (1.0 / 40000)
			amp := m.amp.busy - m.amp.span/(1+float32(v*nvfTheta))
			mlo, top := float32(float32(lo)*(1.0/25)), 255-float32(float32(hi)*(1.0/25))
			shift := float32((0.5 + 0.5/(1+float32(v*0.25))) * (max(0, amp-mlo) - max(0, amp-top)))
			amp = min(amp, max(0, min(mlo+shift, top-shift))+0.3)
			// The chips around the pixel's centre.
			cy, cx := (y+1)/2-1, (x+1)/2-1
			fy, fx := float32(0.75), float32(0.75)
			if y%2 == 1 {
				fy = 0.25
			}
			if x%2 == 1 {
				fx = 0.25
			}
			a := float32(chip(cy, cx)*(1-fy)) + float32(chip(cy+1, cx)*fy)
			b := float32(chip(cy, cx+1)*(1-fy)) + float32(chip(cy+1, cx+1)*fy)
			d := int(float32(shift+float32(amp*(float32(a*(1-fx))+float32(b*fx))))+1024.5) - 1024
			o := 4 * (y*w + x)
			for c := range 3 {
				out[o+c] = uint8(max(0, min(255, int(src[o+c])+d)))
			}
			out[o+3] = src[o+3]
		}
	}
	return out
}

// fastMarked marks a picture in parts of cut columns, given at most rows
// rows at a time and handed out out at a time.
func fastMarked(m *FastMarker, src []uint8, w, h, cut, rows, out int) []uint8 {
	dst := make([]uint8, len(src))
	for x0 := 0; x0 < w; x0 += cut {
		p := m.Part(x0, min(w, x0+cut))
		given := 0
		for y := 0; y < h; y += out {
			until := min(h, y+out)
			for {
				n := min(rows, min(h, until+FastRows)-given)
				p.Rows(src[4*w*given:], 4*w, n, dst[4*w*y:], 4*w, y, until)
				if given += n; given == min(h, until+FastRows) {
					break
				}
			}
		}
	}
	return dst
}

// TestFastMarkSame: the fast mark is that of fastNaive however the picture
// is cut up, at its edges and in pictures smaller than the window too.
func TestFastMarkSame(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 18))
	eachWay(t, func(t *testing.T) {
		for _, s := range [][2]int{{1, 1}, {2, 2}, {3, 1}, {1, 7}, {9, 3}, {17, 4}, {40, 5}, {301, 150}} {
			w, h := s[0], s[1]
			src := make([]uint8, 4*w*h)
			for i := range src {
				// Busy, flat, white and black places.
				switch x := i / 4 % w; {
				case x < w/4:
					src[i] = uint8(r.IntN(256))
				case x < w/2:
					src[i] = uint8(100 + r.IntN(3))
				case x < 3*w/4:
					src[i] = uint8(253 + r.IntN(3))
				default:
					src[i] = uint8(r.IntN(3))
				}
			}
			for _, strength := range []float64{0, 0.5, 16} {
				m, err := NewFastMarker([]byte("user-1234"), NewKey("k"), strength, w, h)
				if err != nil {
					t.Fatal(err)
				}
				want := fastNaive(m, src, w, h)
				for _, c := range [][3]int{{w, h, h}, {128, 1, 1}, {256, 7, 16}, {128, 16, 5}} {
					if got := fastMarked(m, src, w, h, c[0], c[1], c[2]); !bytes.Equal(got, want) {
						t.Fatalf("%d x %d, strength %v, cut %v: not the same", w, h, strength, c)
					}
				}
			}
		}
	})
}

// TestFastMarkOptions: the settings are checked.
func TestFastMarkOptions(t *testing.T) {
	for _, c := range []struct {
		n        int
		strength float64
	}{{0, 1}, {MaxPayload + 1, 1}, {1, -1}, {1, 17}, {1, math.NaN()}} {
		if _, err := NewFastMarker(make([]byte, c.n), NewKey("k"), c.strength, 9, 9); err == nil {
			t.Errorf("%d bytes, strength %v: accepted", c.n, c.strength)
		}
	}
}

// readFast reads the fast mark of w x h NRGBA pixels.
func readFast(px []uint8, w, h int, key string) ([]byte, bool) {
	r := NewFastReader(NewKey(key), w, h)
	for y := range h {
		for i := range r.Windows() {
			x, to := r.Piece(i)
			for j := range to {
				p := px[4*(y*w+x+j):]
				to[j] = uint8((299*int(p[0]) + 587*int(p[1]) + 114*int(p[2]) + 500) / 1000)
			}
		}
		if payload, ok, more := r.Next(); ok || !more {
			return payload, ok
		}
	}
	return nil, false
}

// TestFastRead: marks of every length are read back, from pictures of
// every number of windows side by side and of rows left over, wherever a
// crop makes the tiles start, and none from the picture unmarked.
func TestFastRead(t *testing.T) {
	const w, h = 1100, 600
	src := testutil.Natural(w, h, 9).Pix
	eachWay(t, func(t *testing.T) {
		for n := 1; n <= MaxPayload; n++ {
			payload := bytes.Repeat([]byte{byte(37 * n)}, n)
			m, err := NewFastMarker(payload, NewKey("k"), 1, w, h)
			if err != nil {
				t.Fatal(err)
			}
			marked := fastMarked(m, src, w, h, w, h, h)
			// A crop: from 130 up to 1100 wide and 130 to 600 high.
			cw, ch := 130+(n-1)*970/(MaxPayload-1), 600-(n-1)*470/(MaxPayload-1)
			if n > 16 { // whole marks want a few tiles
				ch = max(ch, 256)
			}
			x0, y0 := (w-cw)*n%(w-cw+1), (h-ch)*7*n%(h-ch+1)
			crop := func(px []uint8) []uint8 {
				o := make([]uint8, 0, 4*cw*ch)
				for y := range ch {
					o = append(o, px[4*((y0+y)*w+x0):][:4*cw]...)
				}
				return o
			}
			if got, ok := readFast(crop(marked), cw, ch, "k"); !ok || !bytes.Equal(got, payload) {
				t.Errorf("%d bytes, %d x %d from %d, %d: read %x, %v", n, cw, ch, x0, y0, got, ok)
			}
			if n%8 == 1 {
				if got, ok := readFast(crop(src), cw, ch, "k"); ok {
					t.Errorf("%d x %d, unmarked: read %x", cw, ch, got)
				}
			}
		}
	})
}

// TestFastWhiten: whiten, in place, gives what localWhiten does, whatever
// the window's height.
func TestFastWhiten(t *testing.T) {
	const w = fastWin
	src := testutil.Natural(w, fastWin, 4).Pix
	for _, h := range []int{32, 33, 130, 136, 200, 240, 255, 256} {
		r := NewFastReader(NewKey("k"), w, h)
		want := make([]float64, w*h)
		got := r.slab[:w*h]
		for i := range want {
			want[i] = float64(src[4*i+1])
			got[i] = float32(want[i])
		}
		want = wide64((&detector{w: w, h: h}).localWhiten(narrow(want), localFloorFirst))
		r.whiten(got, w, h, localFloorFirst)
		for i, v := range want {
			if math.Abs(v-float64(got[i])) > 1e-3 {
				t.Errorf("height %d, row %d: %v, want %v", h, i/w, got[i], v)
				break
			}
		}
	}
}

func BenchmarkFastMark(b *testing.B) {
	const w, h = 2048, 512
	src := testutil.Natural(w, h, 1).Pix
	m, err := NewFastMarker([]byte("user-1234"), NewKey("k"), 1, w, h)
	if err != nil {
		b.Fatal(err)
	}
	b.SetBytes(4 * w * h)
	for b.Loop() {
		fastMarked(m, src, w, h, w, 16, 16)
	}
}
