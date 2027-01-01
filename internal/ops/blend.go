package ops

import (
	"image"
	"math"
	"sync/atomic"
)

// The blend modes of an overlay: how its colour mixes with the colour under
// it where both are there, as libvips' composite (so sharp's blend)
// computes them: the PDF blend modes, but with both colours multiplied by
// their alpha, f their blend, and the result
//
//	B' = (1-aB)*A + (1-aA)*B + aA*aB*f(A, B),  aR = aA + aB*(1-aA)
//
// (A the overlay's, B the image's), then divided by aR and cut to 8 bits.
const (
	BlendOver = iota
	BlendMultiply
	BlendScreen
	BlendOverlay
	BlendDarken
	BlendLighten
	BlendColorDodge
	BlendColorBurn
	BlendHardLight
	BlendSoftLight
	BlendDifference
	BlendExclusion
	// The Porter-Duff operators, and add and saturate, as libvips has them.
	BlendClear
	BlendSource
	BlendIn
	BlendOut
	BlendAtop
	BlendDest
	BlendDestOver
	BlendDestIn
	BlendDestOut
	BlendDestAtop
	BlendXor
	BlendAdd
	BlendSaturate
	blendModes
)

// Consumes reports whether the blend mode changes the image also where the
// overlay is not (clears it).
func Consumes(mode int) bool { return consumes(mode) }

// consumes reports a mode in which the image is gone where the overlay is
// not (its alpha 0 makes the result's 0): there the image turns
// transparent.
func consumes(mode int) bool {
	switch mode {
	case BlendClear, BlendSource, BlendIn, BlendOut, BlendDestIn, BlendDestAtop:
		return true
	}
	return false
}

// porterDuff works out a Porter-Duff mode (or add, saturate) as libvips'
// vips_composite_base_blend: from the overlay's colours A and the image's B,
// multiplied by their alphas aA and aB, the result's alpha and colours
// (multiplied by it); false for a mode that is not one of them.
func porterDuff(mode int, A, B *[3]float64, aA, aB float64) (float64, bool) {
	var aR float64
	switch mode {
	case BlendClear:
		*B = [3]float64{}
		return 0, true
	case BlendSource:
		*B = *A
		return aA, true
	case BlendIn, BlendOut:
		if mode == BlendIn {
			aR = float64(aA * aB)
		} else {
			aR = float64(aA * (1 - aB))
		}
		if aA != 0 {
			for c := range B {
				B[c] = float64(A[c]*aR) / aA
			}
		}
	case BlendAtop:
		aR = aB
		for c := range B {
			B[c] = A[c] + float64((1-aA)*B[c])
		}
	case BlendDest:
		aR = aB
	case BlendDestOver:
		aR = aB + float64(aA*(1-aB))
		for c := range B {
			B[c] = B[c] + float64((1-aB)*A[c])
		}
	case BlendDestIn, BlendDestOut:
		if mode == BlendDestIn {
			aR = float64(aA * aB)
		} else {
			aR = float64((1 - aA) * aB)
		}
		if aB != 0 {
			for c := range B {
				B[c] *= aR / aB
			}
		}
	case BlendDestAtop:
		aR = aA
		for c := range B {
			B[c] = float64((1-aB)*A[c]) + B[c]
		}
	case BlendXor:
		aR = aA + aB - float64(2*aA*aB)
		for c := range B {
			B[c] = float64((1-aB)*A[c]) + float64((1-aA)*B[c])
		}
	case BlendAdd:
		aR = min(1, aA+aB)
		for c := range B {
			B[c] = A[c] + B[c]
		}
	case BlendSaturate:
		aR = min(1, aA+aB)
		t := min(aA, 1-aB)
		for c := range B {
			B[c] = float64(t*A[c]) + B[c]
		}
	default:
		return 0, false
	}
	return aR, true
}

// ValidBlend reports whether m is one of the blend modes.
func ValidBlend(m int) bool { return m >= 0 && m < blendModes }

// The f of each mode, as libvips' vips_composite_base_blend, on colours
// from 0 to 1 multiplied by alpha (a the overlay's, b the image's). Every
// product is rounded before it is added (the explicit float64
// conversions), so that no processor fuses the two and rounds differently.
func fMultiply(a, b float64) float64 { return a * b }
func fScreen(a, b float64) float64   { return a + b - float64(a*b) }
func fOverlay(a, b float64) float64 {
	if b <= 0.5 {
		return 2 * a * b
	}
	return 1 - float64(2*(1-a)*(1-b))
}
func fColorDodge(a, b float64) float64 {
	if a < 1 {
		return min(1, b/(1-a))
	}
	return 1
}
func fColorBurn(a, b float64) float64 {
	if a > 0 {
		return 1 - min(1, (1-b)/a)
	}
	return 0
}
func fHardLight(a, b float64) float64 {
	if a < 0.5 {
		return 2 * a * b
	}
	return 1 - float64(2*(1-a)*(1-b))
}
func fSoftLight(a, b float64) float64 {
	g := math.Sqrt(b)
	if b <= 0.25 {
		g = (float64((float64(16*b)-12)*b) + 4) * b
	}
	if a <= 0.5 {
		return b - float64((1-2*a)*b*(1-b))
	}
	return b + float64((2*a-1)*(g-b))
}
func fDifference(a, b float64) float64 { return math.Abs(b - a) }
func fExclusion(a, b float64) float64  { return a + b - float64(2*a*b) }

// blendOf returns f for a mode.
func blendOf(mode int) func(a, b float64) float64 {
	switch mode {
	case BlendMultiply:
		return fMultiply
	case BlendScreen:
		return fScreen
	case BlendOverlay:
		return fOverlay
	case BlendDarken:
		return math.Min
	case BlendLighten:
		return math.Max
	case BlendColorDodge:
		return fColorDodge
	case BlendColorBurn:
		return fColorBurn
	case BlendHardLight:
		return fHardLight
	case BlendSoftLight:
		return fSoftLight
	case BlendDifference:
		return fDifference
	case BlendExclusion:
		return fExclusion
	}
	return func(a, b float64) float64 { return a }
}

// blendF is blendOf(mode)(a, b), the mode's f called by name: in the loop
// over the pixels that is several times as fast as through the variable.
func blendF(mode int, a, b float64) float64 {
	switch mode {
	case BlendMultiply:
		return fMultiply(a, b)
	case BlendScreen:
		return fScreen(a, b)
	case BlendOverlay:
		return fOverlay(a, b)
	case BlendDarken:
		return min(a, b) // math.Min for levels, which are never NaN or -0
	case BlendLighten:
		return max(a, b)
	case BlendColorDodge:
		return fColorDodge(a, b)
	case BlendColorBurn:
		return fColorBurn(a, b)
	case BlendHardLight:
		return fHardLight(a, b)
	case BlendSoftLight:
		return fSoftLight(a, b)
	case BlendDifference:
		return fDifference(a, b)
	case BlendExclusion:
		return fExclusion(a, b)
	}
	return a
}

// unit is a level from 0 to 1: unit[i] is float64(i)/255.
var unit = func() (u [256]float64) {
	for i := range u {
		u[i] = float64(i) / 255
	}
	return
}()

// drawBlend draws the part r of top (straight colours; its point sp at
// r.Min) over base into out (both multiplied by alpha; base may be out) in
// the given mode, which is not BlendOver.
func drawBlend(out, base *image.RGBA, r image.Rectangle, top *image.NRGBA, sp image.Point, mode int) {
	if _, pd := porterDuff(mode, &[3]float64{}, &[3]float64{}, 0, 0); pd {
		drawPorterDuff(out, base, r, top, sp, mode)
		return
	}
	tab := blendTabOf(mode)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		d := out.Pix[out.PixOffset(r.Min.X, y):][:4*r.Dx()]
		s := top.Pix[top.PixOffset(sp.X, sp.Y+y-r.Min.Y):][:4*r.Dx()]
		for i := 0; i < len(d); i += 4 {
			d, s := d[i:i+4:i+4], s[i:i+4:i+4]
			if s[3] == 0 {
				continue // aA = 0 leaves B as it is
			}
			if s[3] == 255 && d[3] == 255 {
				d[0], d[1], d[2], d[3] = tab.c[s[0]][d[0]], tab.c[s[1]][d[1]], tab.c[s[2]][d[2]], tab.a
				continue
			}
			// blendPixel, with the mode's f called by name.
			aA, aB := unit[s[3]], unit[d[3]]
			aR := aA + float64(aB*(1-aA))
			ar := uint32(uint8(aR * 255))
			notA, notB, both := 1-aA, 1-aB, aA*aB
			for c := 0; c < 3; c++ {
				A := unit[s[c]] * aA
				B := unit[d[c]]
				v := float64(notB*A) + float64(notA*B) + float64(both*blendF(mode, A, B))
				if aR != 1 { // dividing by 1 changes nothing, and takes as long
					v /= aR
				}
				cut := uint32(max(0, min(255, v*255)))
				d[c] = uint8((cut*ar + 127) / 255)
			}
			d[3] = uint8(ar)
		}
	}
}

// blendPixel is drawBlend for one pixel d (multiplied by alpha) under the
// overlay's s (straight), with the mode's f.
func blendPixel(d, s []uint8, f func(a, b float64) float64) {
	aA, aB := float64(s[3])/255, float64(d[3])/255
	aR := aA + float64(aB*(1-aA))
	ar := uint8(aR * 255) // cut, as libvips casts
	for c := 0; c < 3; c++ {
		A := float64(s[c]) / 255 * aA
		B := float64(d[c]) / 255
		v := (float64((1-aB)*A) + float64((1-aA)*B) + float64(aA*aB*f(A, B))) / aR
		cut := uint32(max(0, min(255, v*255)))
		// Kept multiplied by alpha, as the band is.
		d[c] = uint8((cut*uint32(ar) + 127) / 255)
	}
	d[3] = ar
}

// drawPorterDuff is drawBlend for the Porter-Duff modes (and add,
// saturate): every pixel of r, transparent ones of the overlay too.
func drawPorterDuff(out, base *image.RGBA, r image.Rectangle, top *image.NRGBA, sp image.Point, mode int) {
	tab := blendTabOf(mode)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		d := out.Pix[out.PixOffset(r.Min.X, y):][:4*r.Dx()]
		b := base.Pix[base.PixOffset(r.Min.X, y):][:4*r.Dx()]
		s := top.Pix[top.PixOffset(sp.X, sp.Y+y-r.Min.Y):][:4*r.Dx()]
		for i := 0; i < len(d); i += 4 {
			d, b, s := d[i:i+4:i+4], b[i:i+4:i+4], s[i:i+4:i+4]
			if s[3] == 255 && b[3] == 255 {
				d[0], d[1], d[2], d[3] = tab.c[s[0]][b[0]], tab.c[s[1]][b[1]], tab.c[s[2]][b[2]], tab.a
				continue
			}
			porterDuffPixel(d, b, s, mode)
		}
	}
}

// porterDuffPixel is drawPorterDuff for one pixel: b (multiplied by alpha)
// under the overlay's s (straight), into d.
func porterDuffPixel(d, b, s []uint8, mode int) {
	aA, aB := unit[s[3]], unit[b[3]]
	var A, B [3]float64
	for c := 0; c < 3; c++ {
		A[c] = unit[s[c]] * aA
		B[c] = unit[b[c]]
	}
	aR, _ := porterDuff(mode, &A, &B, aA, aB)
	ar := uint8(max(0, min(255, aR*255))) // cut, as libvips casts
	for c := 0; c < 3; c++ {
		var v float64
		if aR > 0 {
			v = B[c] / aR
		}
		cut := uint32(max(0, min(255, v*255)))
		d[c] = uint8((cut*uint32(ar) + 127) / 255)
	}
	d[3] = ar
}

// blendTab is what a mode makes of an opaque pixel of the overlay over an
// opaque pixel of the image: c[s][d] of each colour (the colours do not
// mix) and the alpha a, which is the same for all. Most of what is blended
// is opaque on both sides (a texture over a photograph), and the table
// holds exactly what the arithmetic above gives, which is worked out in
// float64 and is several times slower.
type blendTab struct {
	c [256][256]uint8
	a uint8
}

var blendTabs [blendModes]atomic.Pointer[blendTab]

// blendTabOf is the table of a mode, made when it is first used (64KB).
func blendTabOf(mode int) *blendTab {
	if t := blendTabs[mode].Load(); t != nil {
		return t
	}
	t := new(blendTab)
	_, pd := porterDuff(mode, &[3]float64{}, &[3]float64{}, 0, 0)
	f := blendOf(mode)
	for s := 0; s < 256; s++ {
		for d := 0; d < 256; d++ {
			px := [4]uint8{uint8(d), uint8(d), uint8(d), 255}
			top := [4]uint8{uint8(s), uint8(s), uint8(s), 255}
			if pd {
				porterDuffPixel(px[:], px[:], top[:], mode)
			} else {
				blendPixel(px[:], top[:], f)
			}
			t.c[s][d], t.a = px[0], px[3]
		}
	}
	blendTabs[mode].Store(t)
	return t
}
