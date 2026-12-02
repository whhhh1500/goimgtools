package gifstream

import (
	"bytes"
	"image"
	"io"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// trialFrames are animations of trialSize, by what their frames are like:
// the pixel x, y of frame k.
var trialFrames = map[string]func(k, x, y int) (uint8, uint8, uint8){
	"one palette": func(k, x, y int) (uint8, uint8, uint8) {
		return uint8(x + 3*k), uint8(y + (x*y)>>7), uint8((x ^ y) + 5*k)
	},
	"a palette each": func(k, x, y int) (uint8, uint8, uint8) {
		return uint8(6 * k), uint8(y >> 2 << 2), uint8(k + (x>>6)*60)
	},
	"small changes": func(k, x, y int) (uint8, uint8, uint8) {
		if x > 20*k && x < 20*k+30 && y > 40 && y < 70 {
			return 255, uint8(k * 30), 0
		}
		return uint8(x >> 3 << 3), uint8(y >> 3 << 3), uint8((x + y) >> 4 << 4)
	},
}

var trialSize = image.Pt(160, 120)

// encodeTrial encodes n frames of one of trialFrames.
func encodeTrial(pixel func(k, x, y int) (uint8, uint8, uint8), n int, env *pipeline.Env, o AnimOptions) ([]byte, error) {
	k := 0
	next := func() (pipeline.Source, int, error) {
		if k == n {
			return nil, 0, io.EOF
		}
		m := image.NewNRGBA(image.Rectangle{Max: trialSize})
		for y := 0; y < trialSize.Y; y++ {
			for x := 0; x < trialSize.X; x++ {
				p := m.Pix[m.PixOffset(x, y):]
				p[0], p[1], p[2] = pixel(k, x, y)
				p[3] = 0xff
			}
		}
		k++
		return testutil.ChoppedEnv(m, 17, env), 4, nil
	}
	var out bytes.Buffer
	o.Frames = n
	err := EncodeAnimation(&out, env, o, next)
	return out.Bytes(), err
}

// TestBoundTrialsSameFile: stopping a trial of how a frame codes once it is
// no smaller than the best so far gives the file coding every trial to its
// end gives: one palette, a palette each, frames of small changes, lossy.
func TestBoundTrialsSameFile(t *testing.T) {
	defer func() { boundTrials = true }()
	for name, pixel := range trialFrames {
		for _, lossy := range []int{0, 24} {
			encode := func(bound bool) []byte {
				boundTrials = bound
				out, err := encodeTrial(pixel, 8, pipeline.NewEnv(0, ""), AnimOptions{Lossy: lossy})
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				return out
			}
			if a, b := encode(true), encode(false); !bytes.Equal(a, b) {
				t.Errorf("%s, lossy %d: %d bytes with the trials stopped, %d without", name, lossy, len(a), len(b))
			}
		}
	}
}

// TestSharedTrialsSameFile: with helpers, which make the trials at the same
// time, the file is the same, and it is written under every memory limit
// it is written under without them.
func TestSharedTrialsSameFile(t *testing.T) {
	dir := t.TempDir()
	for name, pixel := range trialFrames {
		for _, o := range []AnimOptions{{}, {Effort: 5}, {Lossy: 24}, {Colors: 40}} {
			encode := func(limit int64, helpers int) ([]byte, error) {
				env := pipeline.NewEnv(limit, dir)
				env.SetHelpers(helpers)
				out, err := encodeTrial(pixel, 4, env, o)
				if u := env.Budget.Used(); u != 0 {
					t.Errorf("%s, %+v, limit %d, %d helpers: %d bytes still reserved", name, o, limit, helpers, u)
				}
				return out, err
			}
			want, err := encode(0, 0)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, helpers := range []int{1, 3, 7, 20} {
				if got, err := encode(0, helpers); err != nil || !bytes.Equal(got, want) {
					t.Errorf("%s, %+v, %d helpers: another file (%v)", name, o, helpers, err)
				}
			}
		}
		written := 0
		for limit := int64(3 << 20); limit < 9<<19; limit += 100 << 10 {
			env := func(helpers int) *pipeline.Env {
				env := pipeline.NewEnv(limit, dir)
				env.SetHelpers(helpers)
				return env
			}
			want, err := encodeTrial(pixel, 2, env(0), AnimOptions{})
			if err != nil {
				continue
			}
			written++
			if got, err := encodeTrial(pixel, 2, env(3), AnimOptions{}); err != nil || !bytes.Equal(got, want) {
				t.Errorf("%s, limit %d: another file with helpers (%v)", name, limit, err)
			}
		}
		if written == 0 {
			t.Errorf("%s: written under none of the limits", name)
		}
		t.Logf("%s: written under %d limits", name, written)
	}
}

// TestShareTrials: there is a probe for each helper besides the first, if
// there are trials for it and room in half the limit.
func TestShareTrials(t *testing.T) {
	for _, c := range []struct {
		lossy, effort, helpers int
		limit                  int64
		expect                 int
	}{
		{0, 0, 0, 0, 1},
		{0, 0, 3, 0, 4},
		{0, 9, 20, 0, 15},
		{0, 8, 20, 0, 3},
		{30, 9, 20, 0, 3},
		{0, 0, 3, 290 << 10, 1},
		{0, 0, 3, 300 << 10, 2},
		{30, 0, 3, 600 << 10, 2},
	} {
		aw, err := NewAnimWriter(&byteCounter{}, AnimConfig{Width: 8, Height: 8, Lossy: c.lossy, Effort: c.effort})
		if err != nil {
			t.Fatal(err)
		}
		env := pipeline.NewEnv(c.limit, "")
		env.SetHelpers(c.helpers)
		done := aw.shareTrials(env)
		if len(aw.probes) != c.expect {
			t.Errorf("%+v: %d probes", c, len(aw.probes))
		}
		done()
		if u := env.Budget.Used(); u != 0 {
			t.Errorf("%+v: %d bytes still reserved", c, u)
		}
	}
}
