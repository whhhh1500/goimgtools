//go:build amd64 && !purego

package ops

import "golang.org/x/sys/cpu"

// useLabSIMD selects the AVX2 conversions to L*a*b* and back and of colours
// to grey, which give the same bytes as the Go code. The purego build tag
// leaves them out.
var useLabSIMD = cpu.X86.HasAVX2

// labK and labsK are the constants of the conversions in single and double
// precision, as the Go code has them (labTable.toLab, fromLab; labsTable).
var (
	labK = [...]float32{
		0.4124564, 0.3575761, 0.1804375,
		0.2126729, 0.7151522, 0.0721750,
		0.0193339, 0.1191920, 0.9503041,
		whiteX, whiteZ, // 9
		116, 16, 500, 200, // 11
		labKappa, 6.0 / 29, // 15
		3.2404542, -1.5371385, -0.4985314, // 17
		-0.9692660, 1.8760108, 0.0415560,
		0.0556434, -0.2040259, 1.0572252,
		1, gammaSteps, 0.5, cbrtSteps, // 26
		0.4124, 0.2126, 0.0193, // 30
		0.3576, 0.7152, 0.1192,
		0.1805, 0.0722, 0.9505,
		labsQuant, 256, 255, // 39
		3.240625, -1.537208, -0.498629, // 42
		-0.968931, 1.875756, 0.041518,
		0.055710, -0.204021, 1.056996,
	}
	labsK = [...]float64{
		95.0470, 100, 108.8827, // 0
		32767.0 / 100.0, 32767, // 3
		256 * 500, 256 * 200, // 5
		903.3, 16.0 / 116.0, 8, // 7
		0.13793, 7.787, 0.2069, // 10
		16, 116, // 13
	}
)

// labTurnSIMD is, for the n pixels of px (a multiple of 8), toLab, L* times
// m[0] plus m[1], a* and b* turned and scaled by m[2] and m[3] (their
// cosine and sine parts), and fromLab. Pixels of alpha 0 are left as they
// are with skip all ones, not with 0. (White is a last bit past the end of the
// table of cube roots, where interpolating gives what labF does.)
//
//go:noescape
func labTurnSIMD(px *byte, n int, t *labTable, m *[4]float32, skip uint32)

// greySIMD is labTable.grey of the n pixels of px, a multiple of 8.
//
//go:noescape
func greySIMD(dst, px *byte, n int, t *labTable)

// toLabSSIMD is labsTable.toLabS of the n pixels of px, a multiple of 4: L*
// into l, a* and b* in turns into ab; cbrt is t.cbrt.
//
//go:noescape
func toLabSSIMD(l *int16, ab *int16, px *byte, n int, t *labsTable, cbrt *float32)

// fromLabSSIMD is labsTable.fromLabS of n colours, a multiple of 4, the
// alpha of each beside it.
//
//go:noescape
func fromLabSSIMD(dst *byte, l *int16, ab *int16, alpha *byte, n int, t *labsTable)

// blurSIMD is, for n values (a multiple of 16), the sum of the nt rows of
// taps times k, plus half, over scale, its fraction dropped. The sums must
// stay below 2^31, the weights below 2^15.
//
//go:noescape
func blurSIMD(dst *int16, taps **int16, k *int32, nt, n int, scale float64, half int32)

// curveSIMD makes dst of n lightnesses, a multiple of 8, and of what they
// are blurred to: l plus the entry of lut (65536 of them) for l - blur, 0
// at its middle, kept within 0 to 32767. Neither l nor blur is below 0.
//
//go:noescape
func curveSIMD(dst, l, blur *int16, n int, lut *int32)

// recombSIMD makes the channels of n pixels, a multiple of 2, sums of all
// four times what m has for each: m[u][v] is how much of channel u goes to
// channel v.
//
//go:noescape
func recombSIMD(px *byte, n int, m *[4][4]float64)

// lightnessSIMD is the whole part of labTable.lightness of the n pixels of
// px, a multiple of 8, at least 0.
//
//go:noescape
func lightnessSIMD(dst, px *byte, n int, t *labTable)
