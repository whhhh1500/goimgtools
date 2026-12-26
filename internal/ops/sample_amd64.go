//go:build amd64 && !purego

package ops

// The samplers of sample.go with AVX2 (see useWindowSIMD), which give the same
// bytes: the same steps, in the same order and precision.

//go:noescape
func bilinear12SIMD(dst *byte, xs, ys *float64, n int, w *window) int

//go:noescape
func bicubic12SIMD(dst *byte, xs, ys *float64, n int, w *window) int

//go:noescape
func bilinearFSIMD(dst *byte, xs, ys *float64, n int, w *window) int

//go:noescape
func bicubicFSIMD(dst *byte, xs, ys *float64, n int, w *window) int

//go:noescape
func bilinear64SIMD(dst *byte, xs, ys *float64, n int, w *window) int

//go:noescape
func bicubic64SIMD(dst *byte, xs, ys *float64, n int, w *window) int
