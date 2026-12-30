package jpegstream

import (
	"bytes"
	"image"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestConvertRows decodes Go's JPEG test files asking for some rows only in
// RGB: the strips must cover the image once, top to bottom, the rows asked
// for (widened to units of the band and 16 rows) and no unit in part be
// RGBA, every RGBA row the one a plain decoding gives and every YCbCr row
// the one KeepYCbCr gives; for an image not decoded from YCbCr, ConvertRows
// declines and the decoding is the plain one.
func TestConvertRows(t *testing.T) {
	defer func(v int) { testMCURows = v }(testMCURows)
	for name, data := range corpus(t) {
		for _, k := range []int{0, 1, 3} {
			for _, helpers := range []int{0, 4} {
				testMCURows = k
				env := func() *pipeline.Env {
					e := pipeline.NewEnv(0, "")
					e.SetHelpers(helpers)
					return e
				}
				plain, err := decodeStream(data, env())
				if err != nil {
					continue // the files that are meant to fail
				}
				h := plain.Bounds().Dy()
				src, err := Open(bytes.NewReader(data), env())
				if err != nil {
					t.Fatal(err)
				}
				src.(*stream).KeepYCbCr()
				raw, err := pipeline.Collect(src)
				src.Close()
				if err != nil {
					t.Fatal(err)
				}
				for _, rows := range [][][2]int{
					{}, {{0, 1}}, {{h / 3, h/3 + 5}}, {{h - 2, h}}, {{1, 3}, {h - 20, h - 17}}, {{0, h}},
				} {
					s, err := Open(bytes.NewReader(data), env())
					if err != nil {
						t.Fatal(err)
					}
					st := s.(*stream)
					ok := st.ConvertRows(0, 0)
					for _, r := range rows {
						st.ConvertRows(r[0], r[1])
					}
					bandRows := (8 * st.d.maxV >> st.d.scale) * st.k
					unit := bandRows
					for unit%16 != 0 {
						unit += bandRows
					}
					kind := make([]byte, h) // 'r' RGBA, 'y' YCbCr
					next := 0
					for {
						m, err := s.Next()
						if err != nil {
							break
						}
						b := m.Bounds()
						if b.Min.Y != next || b.Max.Y > h {
							t.Fatalf("%s k%d h%d %v: strip %v after row %d", name, k, helpers, rows, b, next)
						}
						switch m := m.(type) {
						case *image.RGBA:
							if ok && (b.Min.Y%16 != 0 || b.Max.Y%16 != 0 && b.Max.Y != h) {
								t.Fatalf("%s k%d h%d %v: RGBA strip %v is not cut at 16 rows", name, k, helpers, rows, b)
							}
							p := plain.(*image.RGBA)
							for y := b.Min.Y; y < b.Max.Y; y++ {
								if !bytes.Equal(m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()], p.Pix[p.PixOffset(b.Min.X, y):][:4*b.Dx()]) {
									t.Fatalf("%s k%d h%d %v: RGBA row %d differs from the plain decoding", name, k, helpers, rows, y)
								}
								kind[y] = 'r'
							}
						case *image.YCbCr:
							if !ok {
								t.Fatalf("%s: YCbCr strip though ConvertRows declined", name)
							}
							for y := b.Min.Y; y < b.Max.Y; y++ {
								for x := b.Min.X; x < b.Max.X; x++ {
									if m.At(x, y) != raw.At(x, y) {
										t.Fatalf("%s k%d h%d %v: YCbCr (%d,%d) differs from KeepYCbCr", name, k, helpers, rows, x, y)
									}
								}
								kind[y] = 'y'
							}
						default:
							if ok {
								t.Fatalf("%s: strip %T", name, m)
							}
							for y := b.Min.Y; y < b.Max.Y; y++ {
								kind[y] = 'o'
							}
						}
						next = b.Max.Y
					}
					s.Close()
					if next != h {
						t.Fatalf("%s k%d h%d %v: strips end at row %d of %d", name, k, helpers, rows, next, h)
					}
					if !ok {
						continue
					}
					for _, r := range rows {
						for y := r[0]; y < r[1]; y++ {
							if kind[y] != 'r' {
								t.Fatalf("%s k%d h%d %v: row %d asked for in RGB is %c", name, k, helpers, rows, y, kind[y])
							}
						}
					}
					for u := 0; u < h; u += unit {
						for y := u; y < min(u+unit, h); y++ {
							if kind[y] != kind[u] {
								t.Fatalf("%s k%d h%d %v: the unit from row %d is mixed (row %d)", name, k, helpers, rows, u, y)
							}
						}
					}
					if len(rows) == 0 {
						for y := range kind {
							if kind[y] != 'y' {
								t.Fatalf("%s: row %d converted though none was asked for", name, y)
							}
						}
					}
				}
			}
		}
	}
}
