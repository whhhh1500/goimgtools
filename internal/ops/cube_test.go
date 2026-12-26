package ops

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestCube: a cube gives the same pixels with SIMD as without, and as the
// interpolation written out, for values over the whole range of a table and
// cubes of the smallest and largest sides.
func TestCube(t *testing.T) {
	defer func(v bool) { useWindowSIMD = v }(useWindowSIMD)
	rng := rand.New(rand.NewPCG(111, 112))
	for _, size := range []int{2, 3, 17, 33, 65} {
		n := 3 * size * size * size
		table := make([]int16, n, n+CubeSpare)
		for i := range table {
			if table[i] = int16(rng.IntN(255 << CubePrecision)); size%16 != 1 {
				table[i] = int16(rng.Uint32()) // -32768 to 32767
			}
		}
		m := image.NewNRGBA(image.Rect(0, 0, 97, 60))
		for i := 0; i < len(m.Pix); i += 4 {
			v := rng.Uint32()
			copy(m.Pix[i:], []uint8{uint8(v), uint8(v >> 8), uint8(v >> 16), uint8(v >> 24)})
			if i > 0 && v>>5&3 == 0 {
				copy(m.Pix[i:i+3], m.Pix[i-4:]) // a colour again
			}
			if v>>7&15 == 0 {
				copy(m.Pix[i:], []uint8{255, 255, 255})
			}
		}
		want := bytes.Clone(m.Pix)
		scale := uint32(float64(size-1) / 255.0 * (1 << 18))
		for i := 0; i < len(want); i += 4 {
			var at, s [3]int
			for c := range 3 {
				v := uint32(want[i+c]) * scale
				at[c], s[c] = int(v>>18), int(v&(1<<18-1)>>3)
			}
			for c := range 3 {
				point := func(r, g, b int) int {
					return int(table[3*(at[0]+r+size*(at[1]+g+size*(at[2]+b)))+c])
				}
				mix := func(a, b, s int) int { return (a*(1<<15-s) + b*s) >> 15 }
				plane := func(b int) int {
					return mix(mix(point(0, 0, b), point(1, 0, b), s[0]), mix(point(0, 1, b), point(1, 1, b), s[0]), s[1])
				}
				want[i+c] = uint8(max(0, min((mix(plane(0), plane(1), s[2])+32)>>6, 255)))
			}
		}
		for _, simd := range []bool{false, useWindowSIMD} {
			useWindowSIMD = simd
			src, err := Cube(testutil.Chopped(m, 7), size, table)
			if err != nil {
				t.Fatal(err)
			}
			got, err := pipeline.Collect(src)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.(*image.NRGBA).Pix, want) {
				t.Errorf("side %d, simd %v: other pixels", size, simd)
			}
		}
	}
	if _, err := Cube(testutil.Chopped(image.NewNRGBA(image.Rect(0, 0, 1, 1)), 1), 2, make([]int16, 24)); err == nil {
		t.Error("a table without room to spare is taken")
	}
}
