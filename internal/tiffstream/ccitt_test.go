package tiffstream

import (
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"os"
	"testing"
)

// TestCCITTBlackIsZero: a Group 3 and a Group 4 file as Pillow writes them,
// with PhotometricInterpretation BlackIsZero (libvips writes the same), are
// the picture Pillow and sharp read from them, not its negative. The sums
// are of the RGBA pixels of Pillow's decoding. (The fax files of x/image's
// testdata, WhiteIsZero, are in TestCorpus.)
func TestCCITTBlackIsZero(t *testing.T) {
	for _, name := range []string{"ccitt-g3.tif", "ccitt-g4.tif"} {
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		m, err := decodeStream(data, nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		n := image.NewNRGBA(m.Bounds())
		draw.Draw(n, n.Rect, m, m.Bounds().Min, draw.Src)
		if got, want := fmt.Sprintf("%x", sha256.Sum256(n.Pix))[:16], "e2bff5159034bdb4"; got != want {
			t.Errorf("%s: pixels %s, Pillow's %s", name, got, want)
		}
	}
}
