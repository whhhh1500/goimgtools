//go:build !amd64 || purego

package quant

var useSIMD = false

func ditherSIMD(a *ditherRun) int { panic("unreachable") }

func assignSIMD(a *assignRun) int { panic("unreachable") }

func nearestSIMD(pal, t *[4]int16, n int, d *[256]int32) int { panic("unreachable") }

func activitySIMD(act *uint16, prev, cur, next *byte, n int) { panic("unreachable") }

func weightsSIMD(wt *byte, row *byte, n int) { panic("unreachable") }

func countSIMD(bins *bin, row, wt *byte, n int) { panic("unreachable") }

func cellSIMD(pal, lo, hi *[4]int16, n int, near *[256]int32, in *[32]uint8) {
	panic("unreachable")
}
