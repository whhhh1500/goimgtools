package vp8lenc

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
	"golang.org/x/image/webp"
)

// TestFlatBlocks: images of one colour, with a few pixels of another, of
// every small size (one pixel wide or high among them) are coded without a
// fault and decode to themselves: the blocks of one colour take a short
// cut when the predictors are chosen.
func TestFlatBlocks(t *testing.T) {
	for _, size := range [][2]int{{1, 1}, {1, 2}, {2, 1}, {1, 40}, {40, 1}, {2, 2}, {3, 5}, {16, 16}, {17, 33}, {64, 64}, {65, 130}, {300, 200}} {
		for _, kind := range []string{"flat", "black", "dots", "half"} {
			m := image.NewNRGBA(image.Rect(0, 0, size[0], size[1]))
			for y := 0; y < size[1]; y++ {
				for x := 0; x < size[0]; x++ {
					c := color.NRGBA{200, 120, 40, 255}
					switch {
					case kind == "black":
						c = color.NRGBA{0, 0, 0, 255}
					case kind == "dots" && (x*7+y*13)%97 == 0:
						c = color.NRGBA{uint8(x), uint8(y), 9, 255}
					case kind == "half" && x >= size[0]/2:
						c = color.NRGBA{uint8(x * 3), uint8(y * 5), uint8(x + y), 200}
					}
					m.SetNRGBA(x, y, c)
				}
			}
			for _, effort := range []int{1, 5, 9} {
				var out bytes.Buffer
				env := pipeline.NewEnv(0, t.TempDir())
				if err := Encode(&out, testutil.ChoppedEnv(m, 7, env), &Options{Effort: effort}); err != nil {
					t.Fatalf("%v %s, effort %d: %v", size, kind, effort, err)
				}
				got, err := webp.Decode(bytes.NewReader(out.Bytes()))
				if err != nil {
					t.Fatalf("%v %s, effort %d: %v", size, kind, effort, err)
				}
				for y := 0; y < size[1]; y++ {
					for x := 0; x < size[0]; x++ {
						if a, b := color.NRGBAModel.Convert(got.At(x, y)), m.NRGBAAt(x, y); a != b {
							t.Fatalf("%v %s, effort %d: pixel %d,%d is %v, want %v", size, kind, effort, x, y, a, b)
						}
					}
				}
			}
		}
	}
}
