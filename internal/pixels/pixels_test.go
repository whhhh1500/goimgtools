package pixels

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// TestSame: each loop does what its description says, for rows of any
// length, and writes nothing past them.
func TestSame(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 90 {
		three, four := make([]byte, 3*n), make([]byte, 4*n)
		for i := range three {
			three[i] = uint8(r.Uint32())
		}
		for i := range four {
			four[i] = uint8(r.Uint32())
		}
		check := func(what string, size int, do func(dst []byte), at func(i int) byte) {
			t.Helper()
			dst := bytes.Repeat([]byte{0x5a}, size+40)
			do(dst[:size])
			for i, v := range dst {
				want := uint8(0x5a)
				if i < size {
					want = at(i)
				}
				if v != want {
					t.Fatalf("%s, %d pixels: byte %d is %d, want %d", what, n, i, v, want)
				}
			}
		}
		check("FromRGB", 4*n, func(d []byte) { FromRGB(d, three) }, func(i int) byte {
			if i%4 == 3 {
				return 255
			}
			return three[i/4*3+i%4]
		})
		check("FromBGR", 4*n, func(d []byte) { FromBGR(d, three) }, func(i int) byte {
			if i%4 == 3 {
				return 255
			}
			return three[i/4*3+2-i%4]
		})
		check("ToRGB", 3*n, func(d []byte) { ToRGB(d, four) }, func(i int) byte { return four[i/3*4+i%3] })
		check("ToBGR", 3*n, func(d []byte) { ToBGR(d, four) }, func(i int) byte { return four[i/3*4+2-i%3] })
		for _, opaque := range []bool{false, true} {
			swapped := func(i int) byte {
				if i%4 == 3 {
					if opaque {
						return 255
					}
					return four[i]
				}
				return four[i/4*4+(2-i%4)]
			}
			check("Swap", 4*n, func(d []byte) { Swap(d, four, opaque) }, swapped)
			check("Swap in place", 4*n, func(d []byte) { copy(d, four); Swap(d, d, opaque) }, swapped)
		}
		for bpp := 1; bpp <= 8; bpp++ {
			row := four[:len(four)-min(len(four), n%7)]
			want := bytes.Clone(row)
			for i := bpp; i < len(want); i++ {
				want[i] += want[i-bpp]
			}
			check("Undelta", len(row), func(d []byte) { copy(d, row); Undelta(d, bpp) }, func(i int) byte { return want[i] })
		}
	}
}
