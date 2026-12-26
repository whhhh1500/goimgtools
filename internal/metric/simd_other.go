//go:build !amd64 || purego

package metric

var useSIMD = false

func acrossSIMD(dst, src, wt *float64, n int) { panic("unreachable") }

func downwardSIMD(dst *float64, rows **float64, wt *float64, n int) { panic("unreachable") }

func lumaSIMD(dst *float64, row *byte, n int) { panic("unreachable") }

func productsSIMD(aa, bb, ab, a, b *float64, n int) { panic("unreachable") }

func ratiosSIMD(dst, q *float64, stride, n int, c *[2]float64) { panic("unreachable") }

func levelsSIMD(l *Levels, row *byte, n int) { panic("unreachable") }

func differSIMD(d *Differences, a, b *byte, n int) { panic("unreachable") }

func laplaceSIMD(dst *uint16, up, mid, down *byte, n int) { panic("unreachable") }

func binsSIMD(b *Bins, row *byte, n int) { panic("unreachable") }
