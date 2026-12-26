package vp8lenc

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// noSIMD runs fn with the plain Go loops.
func noSIMD(fn func()) {
	defer func(old bool) { useSIMD = old }(useSIMD)
	useSIMD = false
	fn()
}

// TestResidualsSame: every mode's residuals, of any part of a row, are the
// pixels less predict's, with SIMD and without.
func TestResidualsSame(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pixel := func() uint32 {
		switch r.IntN(3) {
		case 0:
			return r.Uint32()
		case 1:
			return uint32(r.IntN(2)*255)<<24 | uint32(r.IntN(2)*255)<<16 | uint32(r.IntN(2)*255)<<8 | uint32(r.IntN(2)*255)
		}
		return 0x80808080 + uint32(r.IntN(3))*0x01000100 + uint32(r.IntN(3))*0x00010001
	}
	for range 400 {
		w := 2 + r.IntN(60)
		band := make([]uint32, 2*w+1)
		for i := range band {
			band[i] = pixel()
		}
		up, cur := band[:w+1], band[w:2*w]
		x0 := 1 + r.IntN(w-1)
		x1 := x0 + r.IntN(w-x0+1)
		for mode := range uint8(14) {
			out, plain := make([]uint32, w), make([]uint32, w)
			residuals(mode, cur, up, x0, x1, out)
			noSIMD(func() { residuals(mode, cur, up, x0, x1, plain) })
			for x := range out {
				var want uint32
				if x >= x0 && x < x1 {
					want = subPixels(cur[x], predict(mode, cur[x-1], up[x-1], up[x], up[x+1]))
				}
				if out[x] != want || plain[x] != want {
					t.Fatalf("mode %d, pixel %d of %d to %d: %08x and %08x, want %08x", mode, x, x0, x1, out[x], plain[x], want)
				}
			}
		}
	}
}

// TestMatchLenSame: the length of a match is found with SIMD as without.
func TestMatchLenSame(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 20000 {
		n := r.IntN(90)
		buf := make([]uint32, 2*n+7)
		for i := range buf[:n] {
			buf[i] = r.Uint32()
			buf[n+7+i] = buf[i]
		}
		want := n
		for range r.IntN(3) {
			if n > 0 {
				k := r.IntN(n)
				buf[k] ^= 1 << r.IntN(32)
				want = min(want, k)
			}
		}
		if n > 0 && want < n && buf[want] == buf[n+7+want] {
			continue // changed twice, back again
		}
		if got := matchLen(buf, 0, n+7, n); got != want {
			t.Fatalf("%d pixels: %d, want %d", n, got, want)
		}
	}
}

// TestBoxMatchSame: the match at a near distance is found with SIMD as
// without, from the first pixels of an image on.
func TestBoxMatchSame(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for _, w := range []int{1, 5, 9, 40, 300} {
		px := make([]uint32, w*40)
		for i := range px {
			if px[i] = uint32(r.IntN(3)); i >= w && r.IntN(3) == 0 {
				px[i] = px[i-w]
			}
		}
		a := &tokenizer{width: w, buf: px, n: len(px), maxDist: maxDistance, ends: make([]matchEnd, matchEnds), emask: matchEnds - 1}
		b := &tokenizer{width: w, buf: px, n: len(px), maxDist: maxDistance, ends: make([]matchEnd, matchEnds), emask: matchEnds - 1}
		a.setBox(boxDistances(w, boxCodes))
		b.box = a.box
		for pos := range px {
			l, d := a.boxMatch(pos)
			wl, wd := b.boxMatch(pos)
			if l != wl || d != wd {
				t.Fatalf("width %d, pixel %d: %d at %d, want %d at %d", w, pos, l, d, wl, wd)
			}
		}
	}
}

// TestModeOrder: whichever order the modes are tried in, the one that costs
// least is chosen, of several the first in the set.
func TestModeOrder(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	order := newModeOrder()
	for range 5000 {
		n := 1 + r.IntN(14)
		costs := make([]uint32, n)
		for i := range costs {
			costs[i] = uint32(r.IntN(6))
		}
		o := newModeOrder()
		for range 5 {
			o.chosen(r.IntN(n))
		}
		best, bestCost := 0, ^uint32(0)
		for k, i := range o[:n] {
			if limit := modeLimit(k, i, best, bestCost); costs[i] < limit {
				best, bestCost = i, costs[i]
			}
		}
		if want := slices.Index(costs, slices.Min(costs)); best != want {
			t.Fatalf("costs %v tried in the order %v: %d, want %d", costs, o[:n], best, want)
		}
	}
	order.chosen(3)
	if order != (modeOrder{3, 0, 1, 2, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}) {
		t.Error(order)
	}
}
