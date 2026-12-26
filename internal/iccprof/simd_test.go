package iccprof

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// TestConvertRowSame: a row converted is each of its pixels converted, to
// sRGB and into a profile, whatever the curves and the matrix hold, those
// of alpha 0 left as they are.
func TestConvertRowSame(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	ts := map[string]*Transform{}
	for name, icc := range map[string][]byte{
		"P3":    RGBProfile("P3", [2]float64{0.680, 0.320}, [2]float64{0.265, 0.690}, [2]float64{0.150, 0.060}, [2]float64{0.3127, 0.3290}, 0),
		"adobe": RGBProfile("Adobe", [2]float64{0.64, 0.33}, [2]float64{0.21, 0.71}, [2]float64{0.15, 0.06}, [2]float64{0.3127, 0.3290}, 563.0/256),
	} {
		p, err := Parse(icc)
		if err != nil {
			t.Fatal(err)
		}
		ts[name] = p.ToSRGB()
		if ts[name+" from sRGB"], err = Between(nil, p); err != nil {
			t.Fatal(err)
		}
	}
	// Tables and products of every kind, sums past both ends and no
	// numbers among them.
	odd := &Transform{enc: new([3]encoding)}
	zero := 0.0
	for c := range 3 {
		for i := range 256 {
			odd.lin[c][i] = r.Float64()*1.2 - 0.1
		}
		for i := range gammaSteps + 1 {
			odd.enc[c][i] = uint8(r.Uint32())
		}
		for i := range 3 {
			odd.m[c][i] = r.Float64()*1.6 - 0.4
		}
	}
	odd.lin[0][7], odd.lin[1][9], odd.lin[2][11] = zero/zero, 1/zero, -1/zero
	odd.m[1] = [3]float64{1, 0, 0}
	odd.lin[0][20], odd.lin[0][21], odd.lin[0][22] = 1, 1-1e-9, 0
	ts["odd"] = odd
	for name, tr := range ts {
		for w := range 70 {
			pix := make([]byte, 4*w*30)
			for i := range pix {
				if pix[i] = uint8(r.Uint32()); r.IntN(6) == 0 {
					pix[i] = []uint8{0, 255, 7, 9, 11, 20, 21, 22}[r.IntN(8)]
				}
			}
			want := bytes.Clone(pix)
			for i := 0; i < len(want); i += 4 {
				if p := want[i:]; p[3] != 0 {
					p[0], p[1], p[2] = tr.Convert(p[0], p[1], p[2])
				}
			}
			if tr.ConvertRow(pix); !bytes.Equal(pix, want) {
				t.Fatalf("%s: %d pixels: another row", name, w*30)
			}
		}
	}
}
