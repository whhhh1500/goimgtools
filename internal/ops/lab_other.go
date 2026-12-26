//go:build !amd64 || purego

package ops

var useLabSIMD = false

func labTurnSIMD(px *byte, n int, t *labTable, m *[4]float32, skip uint32) {
	panic("unreachable")
}

func greySIMD(dst, px *byte, n int, t *labTable) { panic("unreachable") }

func toLabSSIMD(l *int16, ab *int16, px *byte, n int, t *labsTable, cbrt *float32) {
	panic("unreachable")
}

func fromLabSSIMD(dst *byte, l *int16, ab *int16, alpha *byte, n int, t *labsTable) {
	panic("unreachable")
}

func blurSIMD(dst *int16, taps **int16, k *int32, nt, n int, scale float64, half int32) {
	panic("unreachable")
}

func curveSIMD(dst, l, blur *int16, n int, lut *int32) { panic("unreachable") }

func recombSIMD(px *byte, n int, m *[4][4]float64) { panic("unreachable") }

func lightnessSIMD(dst, px *byte, n int, t *labTable) { panic("unreachable") }
