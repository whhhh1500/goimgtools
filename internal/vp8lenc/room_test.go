package vp8lenc

import (
	"bytes"
	"image"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestRoom: what the stages before the encoder hold of the budget at the
// moment it plans, which with threads differs from run to run, makes no
// difference to the file as long as it stays within the allowance.
func TestRoom(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 3000, 120))
	for y := range 120 {
		for x := range 3000 {
			i := m.PixOffset(x, y)
			v := x*x/900 + y*y/70 + x*y/500
			m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = uint8(v), uint8(v>>1+x/40), uint8(v*3+y), 255
		}
	}
	for _, limit := range []int64{6 << 20, 12 << 20, 0} {
		var want []byte
		for _, held := range []int64{0, 900 << 10, 1700 << 10} {
			for _, helpers := range []int{0, 3} {
				env := pipeline.NewEnv(limit, t.TempDir())
				env.SetHelpers(helpers)
				if err := env.Budget.Reserve(held, "test"); err != nil {
					t.Fatal(err)
				}
				var buf bytes.Buffer
				if err := Encode(&buf, testutil.ChoppedEnv(m, 16, env), nil); err != nil {
					t.Errorf("limit %d, %d held, %d helpers: %v", limit, held, helpers, err)
					continue
				}
				if want == nil {
					want = buf.Bytes()
				}
				if !bytes.Equal(buf.Bytes(), want) {
					t.Errorf("limit %d, %d held, %d helpers: another file (%d bytes, not %d)", limit, held, helpers, buf.Len(), len(want))
				}
				if u := env.Budget.Used(); u != held {
					t.Errorf("limit %d, %d held, %d helpers: %d bytes in use at the end", limit, held, helpers, u)
				}
			}
		}
	}
}
