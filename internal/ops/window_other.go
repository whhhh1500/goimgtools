//go:build !amd64 || purego

package ops

var useWindowSIMD = false

func claheSumSIMD(hist, cols *uint64, width int) { panic("unreachable") }

func claheRunSIMD(res *uint16, hist, cols *uint64, src *byte, ramp *uint16, ahead, n int, lim uint32) {
	panic("unreachable")
}

func rankSIMD(dst *byte, rows **byte, size, n int, need uint32) { panic("unreachable") }

func tapsSIMD(dst, cur *byte, taps **byte, k *int32, nt, n int, scale, offset float64, plain bool) {
	panic("unreachable")
}

func kernelTapsSIMD(dst, cur *byte, rows **byte, k *float32, size, n int, offset float32, alpha uint32) {
	panic("unreachable")
}

func blendSIMD(d, c *byte, f float32, n int) { panic("unreachable") }

func cubeSIMD(px *byte, n int, table *int16, steps *[3][256]cubeStep, row, plane int) {
	panic("unreachable")
}

func mildSIMD(out, up, mid, down *byte, n int, alpha bool) { panic("unreachable") }
