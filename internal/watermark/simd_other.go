//go:build !amd64 || purego

package watermark

var useSIMD = false

func lumaSIMD(l *float64, mn, mx, px *byte, n int) { panic("unreachable") }

func addBytesSIMD(acc *uint32, b *byte, n int, less bool) { panic("unreachable") }

func squaresSIMD(sum, sum2 *float64, rows **float64, count, n int) { panic("unreachable") }

func markSIMD(dst, src *byte, a *markRun, fa, fb *float64, n int) { panic("unreachable") }

func lanesSIMD(a *complex64, n int, tw *complex64, inverse bool) { panic("unreachable") }

func rowsInSIMD(buf, a *complex64, stride int, rev *int32, n int) { panic("unreachable") }

func turnSIMD(dst, src *complex64, dstRow, srcRow, dstStep, srcStep, count int) {
	panic("unreachable")
}

func placesSIMD(at *int32, m *mapping, y, x float64, n int, affine bool) {
	panic("unreachable")
}

func sampleSIMD(out *float64, m *float32, w, h, q int, fy, fx *float64, n int) {
	panic("unreachable")
}

func slideSIMD(out *float32, sums *float64, in, gone *float32, by float64, n int) {
	panic("unreachable")
}

func aboveSIMD(dst *byte, v, edges *float32, count, n int) {
	panic("unreachable")
}

func foldSIMD(acc *[2]float64, at *int32, v *float64, n int) {
	panic("unreachable")
}

func takeSIMD(blk *[2]block, src *float64, stride int, sums *[2]float64) {
	panic("unreachable")
}

func shapeSIMD(a *complex64, blk *[2]block, mean *[2]float64, win *[localBlock]float64) {
	panic("unreachable")
}

func sizesSIMD(mag *[2]block, a *complex64) {
	panic("unreachable")
}

func evenSIMD(dst, a *complex64, sm *[2]block, base *block) {
	panic("unreachable")
}

func box3SIMD(dst, v, tmp *block, by float32) {
	panic("unreachable")
}

func layRealSIMD(out *float64, stride int, a *complex64, win *[localBlock]float64) {
	panic("unreachable")
}

func layImagSIMD(out *float64, stride int, a *complex64, win *[localBlock]float64) {
	panic("unreachable")
}

func slide64SIMD(out, sums, in, gone *float64, by float64, n int) {
	panic("unreachable")
}

func cmulSIMD(a, b *complex64, n int) {
	panic("unreachable")
}

func fastMarkSIMD(dst, src *byte, sum, lo, hi *uint16, sum2 *uint32, f *float32, a *fastAmp, n int) {
	panic("unreachable")
}

func swapSIMD(sum, lo, hi *uint16, sum2 *uint32, old, in *byte, n int) {
	panic("unreachable")
}
