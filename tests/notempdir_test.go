package tests

import (
	"bytes"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/internal/testutil"
)

// TestNoTempDirWorks: with a temporary directory that cannot be written,
// what the memory limit has room for is written all the same, the bytes
// those of a run with one: what would be staged in a file stays in memory.
func TestNoTempDirWorks(t *testing.T) {
	small, mid, wide := testutil.Natural(120, 90, 1), testutil.Natural(1200, 800, 2), testutil.Natural(2000, 1300, 3)
	for name, c := range map[string]struct {
		limit   int64
		threads int
		make    func() *Image
	}{
		"level 10, few colours": {56 << 20, 1, func() *Image { return FromImage(small).PNG(PNGOptions{CompressionLevel: 10, Colors: 32}) }},
		"level 10, turned":      {56 << 20, 1, func() *Image { return FromImage(small).Rotate(30).PNG(PNGOptions{CompressionLevel: 10}) }},
		"level 10, blurred":     {56 << 20, 1, func() *Image { return FromImage(small).Blur(20).PNG(PNGOptions{CompressionLevel: 10}) }},
		"smart crop": {0, 1, func() *Image {
			return FromImage(wide).Resize(1200, 1200, ResizeOptions{Fit: FitCover, Interesting: InterestingAttention}).JPEG()
		}},
		"histograms of columns": {0, 8, func() *Image { return FromImage(mid).CLAHE(CLAHEOptions{Width: 40, Height: 40}).PNG() }},
		"a turn, staged whole":  {0, 4, func() *Image { return FromImage(mid).Rotate(90).JPEG() }},
	} {
		want, err := c.make().MemoryLimit(c.limit).Threads(c.threads).TempDir(t.TempDir()).ToBytes()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := c.make().MemoryLimit(c.limit).Threads(c.threads).TempDir(t.TempDir() + "/missing").ToBytes()
		if err != nil {
			t.Errorf("%s, no directory: %v", name, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s: other bytes with no directory", name)
		}
	}
}
