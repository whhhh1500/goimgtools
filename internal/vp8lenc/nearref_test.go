package vp8lenc

import "testing"

// TestRoundingAsBranches: the rounding without branches is the one with
// them, for every value and prediction beside boundaries of every kind.
func TestRoundingAsBranches(t *testing.T) {
	for _, q := range []int{1, 2, 4, 8, 16, 32} {
		for b := 0; b < 256; b += 5 {
			for v := range 256 {
				for p := range 256 {
					got, want := nearLosslessComponent(uint8(v), uint8(p), uint8(b), q), nearLosslessComponentRef(uint8(v), uint8(p), uint8(b), q)
					if got != want {
						t.Fatalf("value %d, prediction %d, boundary %d, step %d: %d, want %d", v, p, b, q, got, want)
					}
				}
			}
		}
	}
}

// nearLosslessComponentRef is nearLosslessComponent as libwebp has it.
func nearLosslessComponentRef(value, predict, boundary uint8, q int) uint8 {
	residual := int(value - predict)
	boundaryResidual := int(boundary - predict)
	lower := residual &^ (q - 1)
	upper := lower + q
	// Ties go to the value nearer the prediction.
	bias := 0
	if int(boundary-value) < boundaryResidual {
		bias = 1
	}
	if residual-lower < upper-residual+bias {
		if residual > boundaryResidual && lower <= boundaryResidual {
			// Half the step, not to cross the boundary.
			return uint8(lower + q>>1)
		}
		return uint8(lower)
	}
	if residual <= boundaryResidual && upper > boundaryResidual {
		return uint8(lower + q>>1)
	}
	return uint8(upper)
}
