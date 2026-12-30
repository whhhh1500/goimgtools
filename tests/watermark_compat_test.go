package tests

import (
	"os"
	"testing"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/inspect"
)

// TestWatermarkCompat: marks made by a release (a picture of 400 x 300,
// each kind, saved as JPEG 85) are read by every later one; the mark's
// format is part of what a release promises, as its API is. (fast.jpg is of
// the code WatermarkFast was added with.)
func TestWatermarkCompat(t *testing.T) {
	for f, want := range map[string]string{"blind-0.2.0.jpg": "made by 0.2.0", "screen-0.2.0.jpg": "made by 0.2.0", "fast.jpg": "the first fast mark"} {
		b, err := os.ReadFile("testdata/watermark/" + f)
		if err != nil {
			t.Fatal(err)
		}
		got, ok, err := inspect.ReadWatermark(FromBytes(b), "release key")
		if err != nil || !ok || string(got) != want {
			t.Errorf("%s: read %q, %v, %v", f, got, ok, err)
		}
		if got, ok, _ := inspect.ReadWatermark(FromBytes(b), "another key"); ok {
			t.Errorf("%s: read %q with another key", f, got)
		}
	}
	b, err := os.ReadFile("testdata/watermark/fast.jpg")
	if err != nil {
		t.Fatal(err)
	}
	if got, ok, err := inspect.ReadWatermarkFast(FromBytes(b), "release key"); err != nil || !ok || string(got) != "the first fast mark" {
		t.Errorf("ReadWatermarkFast: read %q, %v, %v", got, ok, err)
	}
}
