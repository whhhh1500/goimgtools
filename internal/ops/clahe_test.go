package ops

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestClaheColumns: CLAHE by the histograms of columns, in Go and with
// SIMD, on one thread and shared out, gives the bytes of the window counted
// row by row, for windows odd and even, larger than the picture, and
// slopes that cut much and nothing.
func TestClaheColumns(t *testing.T) {
	defer func(v bool) { useWindowSIMD = v }(useWindowSIMD)
	simd := useWindowSIMD
	for i, sz := range [][2]int{{1, 1}, {3, 90}, {131, 67}, {700, 40}} {
		big := testutil.Natural(sz[0]+40, sz[1]+40, uint64(i)+5)
		m := image.NewNRGBA(image.Rect(0, 0, sz[0], sz[1]))
		draw.Draw(m, m.Rect, big, image.Pt(20, 20), draw.Src)
		for k := 3; k < len(m.Pix); k += 28 {
			m.Pix[k] = uint8(k) // some transparency
		}
		run := func(width, height, slope int, columns bool, threads int) []byte {
			env := pipeline.NewEnv(0, "")
			env.SetHelpers(threads - 1)
			src, err := CLAHE(testutil.ChoppedEnv(m, 13, env), width, height, slope)
			if err != nil {
				t.Fatal(err)
			}
			w := src.(*windowStage)
			if !columns {
				w.whole = nil
			} else if w.whole == nil && (useWindowSIMD || height >= 24) {
				t.Fatalf("%dx%d: not made by columns", width, height)
			}
			img, err := pipeline.Collect(src)
			if err != nil {
				t.Fatal(err)
			}
			if err := src.Close(); err != nil || env.Budget.Used() != 0 {
				t.Fatalf("%v, %d bytes left reserved", err, env.Budget.Used())
			}
			return img.(*image.NRGBA).Pix
		}
		for _, win := range [][3]int{{64, 64, 3}, {1, 24, 1}, {5, 6, 2}, {17, 31, 2}, {170, 25, 5}, {2, 200, 4096}, {90, 90, 1 << 30}} {
			want := run(win[0], win[1], win[2], false, 1)
			for _, s := range []bool{false, simd} {
				useWindowSIMD = s
				for _, threads := range []int{1, 6} {
					name := fmt.Sprintf("%v window %v, simd %v, %d threads", sz, win, s, threads)
					if !bytes.Equal(run(win[0], win[1], win[2], true, threads), want) {
						t.Errorf("%s: other pixels", name)
					}
				}
			}
		}
	}
}

// TestClaheRoom: the histograms CLAHE keeps to save time leave the room to
// what comes after them: with many threads under a small limit they take at
// most a sixteenth of it, and none where half is in use already or what is
// to be left free has no room for them; the pixels are the same.
func TestClaheRoom(t *testing.T) {
	m := testutil.Natural(900, 120, 4)
	var want []byte
	for _, c := range []struct {
		limit, used, later int64
		helpers            int
		columns            bool
	}{{0, 0, 0, 0, true}, {8 << 20, 0, 0, 15, true}, {8 << 20, 4 << 20, 0, 15, false}, {1200 << 10, 0, 0, 15, false}, {8 << 20, 0, 8 << 20, 15, false}} {
		env := pipeline.NewEnv(c.limit, t.TempDir())
		env.SetHelpers(c.helpers)
		plain, err := newWindow(testutil.ChoppedEnv(m, 13, env), 16, func() func(win [][]uint8, dst []uint8) { return nil })
		if err != nil {
			t.Fatal(err)
		}
		rows := plain.reserved
		plain.Close()
		if err := env.Budget.Reserve(c.used, "test"); err != nil {
			t.Fatal(err)
		}
		env.Budget.LeaveFree(c.later)
		src, err := CLAHE(testutil.ChoppedEnv(m, 13, env), 32, 32, 3)
		if err != nil {
			t.Fatal(err)
		}
		w := src.(*windowStage)
		if hist := w.reserved - rows; hist > env.Budget.Limit()/16 || (w.whole != nil) != c.columns || (hist > 0) != c.columns {
			t.Errorf("limit %d, %d in use: %d bytes for histograms, made by columns: %v", c.limit, c.used, hist, w.whole != nil)
		}
		img, err := pipeline.Collect(src)
		if err != nil {
			t.Fatalf("limit %d: %v", c.limit, err)
		}
		if got := img.(*image.NRGBA).Pix; want == nil {
			want = got
		} else if !bytes.Equal(got, want) {
			t.Errorf("limit %d, %d in use: other pixels", c.limit, c.used)
		}
		if err := src.Close(); err != nil || env.Budget.Used() != c.used {
			t.Fatalf("%v, %d bytes reserved, want %d", err, env.Budget.Used(), c.used)
		}
	}
}
