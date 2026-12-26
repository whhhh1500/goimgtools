//go:build !amd64 || purego

package ops

func bilinear12SIMD(dst *byte, xs, ys *float64, n int, w *window) int { panic("unreachable") }

func bicubic12SIMD(dst *byte, xs, ys *float64, n int, w *window) int { panic("unreachable") }

func bilinearFSIMD(dst *byte, xs, ys *float64, n int, w *window) int { panic("unreachable") }

func bicubicFSIMD(dst *byte, xs, ys *float64, n int, w *window) int { panic("unreachable") }

func bilinear64SIMD(dst *byte, xs, ys *float64, n int, w *window) int { panic("unreachable") }

func bicubic64SIMD(dst *byte, xs, ys *float64, n int, w *window) int { panic("unreachable") }
