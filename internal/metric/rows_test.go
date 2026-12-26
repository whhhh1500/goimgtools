package metric

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// TestRowsSame: the row passes, eight or more places at a time where they
// can, give what the plain sums give.
func TestRowsSame(t *testing.T) {
	was := useSIMD
	defer func() { useSIMD = was }()
	r := rand.New(rand.NewPCG(1, 2))
	for _, useSIMD = range []bool{false, was} {
		for _, n := range []int{1, 2, 7, 8, 9, 31, 100, 257} {
			for kind := range 4 {
				a, b := make([]uint8, 4*n), make([]uint8, 4*n)
				for i := range a {
					a[i], b[i] = uint8(r.Uint32()), uint8(r.Uint32())
					switch {
					case kind == 1 && i/4%3 > 0:
						b[i] = a[i]
					case kind == 2 && i%4 == 3 && r.IntN(2) == 0:
						a[i], b[i] = 0, uint8(r.IntN(2))
					case kind == 3:
						a[i], b[i] = 255, uint8(r.IntN(2)*255)
					}
				}
				// Differences.
				var d Differences
				for x := 0; x < 4*n; x += 4 {
					p, q := a[x:x+4], b[x:x+4]
					if slices.Equal(p, q) || p[3]|q[3] == 0 {
						continue
					}
					d.Pixels++
					for c := range 4 {
						v := max(int(p[c])-int(q[c]), int(q[c])-int(p[c]))
						d.Most = max(d.Most, uint64(v))
						if c < 3 {
							d.Color += uint64(v * v)
						} else {
							d.Alpha += uint64(v * v)
						}
					}
				}
				if got := DifferencesOf(a, b); got != d {
					t.Errorf("%d pixels of kind %d: differences %v, want %v", n, kind, got, d)
				}
				// Levels.
				l := Levels{Min: [4]uint8{255, 255, 255, 255}}
				for i, v := range a {
					c := i % 4
					l.Min[c], l.Max[c] = min(l.Min[c], v), max(l.Max[c], v)
					l.Sum[c] += uint64(v)
					l.Square[c] += uint64(v) * uint64(v)
				}
				if got := LevelsOf(a); got != l {
					t.Errorf("%d pixels of kind %d: levels %v, want %v", n, kind, got, l)
				}
				// The Laplacian of the first 4n levels.
				got := make([]uint16, 4*n)
				up := b
				Laplacian(got, up, a, b)
				for x := range a {
					want := int(up[x]) + int(b[x]) + int(a[max(x-1, 0)]) + int(a[min(x+1, len(a)-1)]) - 4*int(a[x]) + 1020
					if int(got[x]) != want {
						t.Fatalf("%d levels of kind %d: Laplacian at %d is %d, want %d", 4*n, kind, x, got[x], want)
					}
				}
				// Bins, of opaque pixels.
				for i := 3; i < 4*n; i += 4 {
					a[i] = 255
				}
				bins, want := new(Bins), new(Bins)
				bins.Add(a)
				for x := 0; x < 4*n; x += 4 {
					k := &want[int(a[x])/16*256+int(a[x+1])/16*16+int(a[x+2])/16]
					*k = [4]uint64{k[0] + uint64(a[x]), k[1] + uint64(a[x+1]), k[2] + uint64(a[x+2]), k[3] + 1}
				}
				if *bins != *want {
					t.Errorf("%d pixels of kind %d: other bins", n, kind)
				}
			}
		}
		// A row whose sums pass 32 bits in one run.
		row := slices.Repeat([]uint8{255}, 4*200003)
		l := LevelsOf(row)
		if l.Sum != [4]uint64{255 * 200003, 255 * 200003, 255 * 200003, 255 * 200003} || l.Square[2] != 65025*200003 {
			t.Errorf("a long row: %v", l)
		}
	}
}
