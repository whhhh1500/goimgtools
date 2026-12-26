//go:build !amd64 || purego

package resize

var useRowSIMD = false

func sumsSIMD(acc *[4]float64, rows **[4]float64, contribs *contrib, taps, at, n int) {
	panic("unreachable")
}

func putSIMD(dst *byte, acc *[4]float64, n int, inv float64) { panic("unreachable") }

func pillowAcrossSIMD(dst, src *byte, first, count, k *int32, ksize, n int) { panic("unreachable") }

func pillowDownSIMD(dst *byte, rows **byte, k *int32, taps, n int) { panic("unreachable") }

func linearSIMD(row *[4]float64, n int, decode *float32) (done int) { panic("unreachable") }

func nrgbaRowSIMD(out *[4]float64, pix *byte, n int) { panic("unreachable") }
