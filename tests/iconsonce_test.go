package tests

import (
	"bytes"
	"errors"
	"image"
	"testing"
	"time"

	. "github.com/whhhh1500/goimgtools"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// panicsAt is a source that panics at its n-th strip.
type panicsAt struct {
	pipeline.Source
	n int
}

func (p *panicsAt) Next() (image.Image, error) {
	if p.n--; p.n == 0 {
		panic("a source that panics")
	}
	return p.Source.Next()
}

// TestIconsOnce: the sizes of an ICO and of an ICNS are made in one reading
// of the image, side by side. The file is the same whatever the threads, and
// the same where the memory limit has them made in turn instead; and an
// image that panics half way is an error, with nobody left waiting.
func TestIconsOnce(t *testing.T) {
	jpg := must(FromImage(photoLike(2000, 1500)).JPEG().ToBytes())
	kinds := map[string]func(m *Image) *Image{
		"ico": func(m *Image) *Image {
			return m.ICO(ICOOptions{CompressionLevel: 1, Sizes: []int{16, 24, 32, 48, 64, 128, 256}})
		},
		"icns": func(m *Image) *Image { return m.ICNS(ICNSOptions{CompressionLevel: 1}) },
	}
	for name, kind := range kinds {
		want := must(kind(FromBytes(jpg)).ToBytes())
		for _, c := range []struct {
			threads int
			limit   int64
		}{{4, 0}, {1, 3 << 20}, {4, 6 << 20}, {4, 8 << 20}} {
			m := FromBytes(jpg).Threads(c.threads).TempDir(t.TempDir())
			if c.limit > 0 {
				m = m.MemoryLimit(c.limit)
			}
			got, err := kind(m).ToBytes()
			if err != nil {
				t.Errorf("%s, %d threads, limit %d: %v", name, c.threads, c.limit, err)
			} else if !bytes.Equal(got, want) {
				t.Errorf("%s, %d threads, limit %d: not the file of one thread and the default limit", name, c.threads, c.limit)
			}
		}
		for _, threads := range []int{1, 2, 4} {
			m := FromBytes(jpg).Threads(threads).Pipe(OperationFunc(func(s pipeline.Source) (pipeline.Source, error) {
				return &panicsAt{Source: s, n: 2}, nil
			}))
			done := make(chan error, 1)
			go func() {
				_, err := kind(m).ToBytes()
				done <- err
			}()
			select {
			case err := <-done:
				var pe *pipeline.PanicError
				if !errors.As(err, &pe) {
					t.Errorf("%s, %d threads: a panic in the image gave %v", name, threads, err)
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("%s, %d threads: a panic in the image leaves the writer waiting", name, threads)
			}
		}
	}
}
