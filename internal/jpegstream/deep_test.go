package jpegstream

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// onlyAt hides an image's type, so that its pixels are read with At.
type onlyAt struct{ image.Image }

// TestEncodeDeep: images of 16 bits a sample, whole or a part of another,
// are encoded as with their pixels read one by one.
func TestEncodeDeep(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	rect := image.Rect(-3, 2, 60, 51)
	c, n, g := image.NewRGBA64(rect), image.NewNRGBA64(rect), image.NewGray16(rect)
	for _, pix := range [][]uint8{c.Pix, n.Pix, g.Pix} {
		for i := range pix {
			pix[i] = uint8(r.Uint32())
		}
	}
	part := image.Rect(1, 5, 40, 48)
	for _, m := range []image.Image{c, n, g, c.SubImage(part), n.SubImage(part), g.SubImage(part)} {
		var out [2]bytes.Buffer
		for i, m := range []image.Image{m, onlyAt{m}} {
			if err := Encode(&out[i], pipeline.FromImage(m, pipeline.NewEnv(16<<20, t.TempDir())), &Options{Quality: 90}); err != nil {
				t.Fatal(err)
			}
		}
		if !bytes.Equal(out[0].Bytes(), out[1].Bytes()) {
			t.Fatalf("%T, %v: another file", m, m.Bounds())
		}
	}
}
