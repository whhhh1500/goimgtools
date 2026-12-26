package vp8enc

import (
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestSpoolBits: blocks and modes come back as they were written, whatever
// the levels and the sizes of the buffers; past the end are zeros.
func TestSpoolBits(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	type mb struct {
		skip, i4 bool
		uv       uint8
		modes    [16]uint8
		first    int
		last     int
		lv       [16]int16
	}
	for round := range 60 {
		mbs := make([]mb, r.IntN(3000))
		for i := range mbs {
			m := &mbs[i]
			m.skip, m.i4, m.uv = r.IntN(2) == 0, r.IntN(2) == 0, uint8(r.IntN(4))
			for k := range m.modes {
				if m.i4 {
					m.modes[k] = uint8(r.IntN(10))
				}
			}
			if !m.i4 {
				m.modes[0] = uint8(r.IntN(4))
			}
			m.first = r.IntN(2)
			m.last = m.first - 1 + r.IntN(17-m.first)
			if m.last < m.first {
				m.last = -1
			}
			for k := m.first; k <= m.last; k++ {
				m.lv[k] = int16(r.IntN(9) - 4)
				switch r.IntN(20) {
				case 0:
					m.lv[k] = int16(r.IntN(200) - 100)
				case 1:
					m.lv[k] = int16(r.Uint32())
				}
			}
		}
		env := pipeline.NewEnv(1<<30, t.TempDir())
		st := newStore(env)
		size := []int{8, 100, 4096}[round%3]
		var w bitOut
		st.Write([]byte{1, 2, 3})
		w.init(st, make([]byte, size))
		for i := range mbs {
			w.spoolModes(mbs[i].skip, mbs[i].i4, &mbs[i].modes, mbs[i].uv)
			w.spoolBlock(mbs[i].first, mbs[i].last, &mbs[i].lv)
		}
		if err := w.finish(); err != nil {
			t.Fatal(err)
		}
		end := st.Size()
		st.Write([]byte{255, 255, 255, 255, 255, 255, 255, 255, 255})
		var in bitIn
		in.init(st, 3, end, make([]byte, []int{8, 77, 4096}[r.IntN(3)]))
		for i := range mbs {
			want := &mbs[i]
			got := mb{first: want.first}
			got.skip, got.i4, got.uv = in.modes(&got.modes)
			if got.last = in.block(got.first, &got.lv); got != *want {
				t.Fatalf("round %d, entry %d of %d: %+v, want %+v", round, i, len(mbs), got, *want)
			}
		}
		for in.n%8 != 0 {
			if in.take(1) != 0 {
				t.Fatal("the last byte does not end in zeros")
			}
		}
		if v := in.take(32); in.err != nil || v != 0 && in.off == end && in.r == in.k {
			t.Fatalf("past the end: %x, %v", v, in.err)
		}
		st.Close()
	}
}
