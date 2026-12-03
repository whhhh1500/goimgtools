package jpegstream

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/draw"
	"os"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestProgressiveRestart: progressive JPEGs with restart markers and
// subsampled chroma, as Pillow writes them with restart_marker_blocks (75×53,
// so the scans of one component skip blocks outside the image), decode to
// Pillow's pixels; the sums are of the RGBA pixels of Pillow's decoding. In a
// scan of one component the restart interval counts the blocks within the
// image, not the MCUs of the frame.
func TestProgressiveRestart(t *testing.T) {
	for _, c := range []struct{ file, sum string }{
		{"prog-rst-420.jpg", "98ba9827ed0c82a2"},
		{"prog-rst-422.jpg", "f2b4f88813d20890"},
	} {
		data, err := os.ReadFile("testdata/" + c.file)
		if err != nil {
			t.Fatal(err)
		}
		for _, rows := range []int{0, 1} {
			testMCURows = rows
			src, err := Open(bytes.NewReader(data), nil)
			if err != nil {
				t.Fatal(err)
			}
			m, err := pipeline.Collect(src)
			src.Close()
			testMCURows = 0
			if err != nil {
				t.Errorf("%s, bands of %d MCU rows: %v", c.file, rows, err)
				continue
			}
			n := image.NewNRGBA(m.Bounds())
			draw.Draw(n, n.Rect, m, m.Bounds().Min, draw.Src)
			if got := fmt.Sprintf("%x", sha256.Sum256(n.Pix))[:16]; got != c.sum {
				t.Errorf("%s, bands of %d MCU rows: pixels %s, Pillow's %s", c.file, rows, got, c.sum)
			}
		}
	}
}
