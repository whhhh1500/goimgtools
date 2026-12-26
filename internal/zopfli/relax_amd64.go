//go:build amd64 && !purego

package zopfli

import "golang.org/x/sys/cpu"

// useSIMD selects relaxSIMD. The purego build tag leaves it out.
var useSIMD = cpu.X86.HasAVX2

// relaxSIMD is relaxGo with AVX2, for kEnd of 6 or more: seg, costs and
// lengths point to the first of each.
//
//go:noescape
func relaxSIMD(t *relaxTables, seg *byte, costs *uint32, lengths *uint16, kEnd int, minCost, cost float64)
