//go:build !amd64 || purego

package zopfli

var useSIMD = false

func relaxSIMD(t *relaxTables, seg *byte, costs *uint32, lengths *uint16, kEnd int, minCost, cost float64) {
	panic("unreachable")
}
