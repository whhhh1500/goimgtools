package tgastream

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"

	"github.com/whhhh1500/goimgtools/internal/testutil"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestPackRow: Pillow's packets: two equal pixels start a run, a literal
// stops before them, 128 pixels at most a packet.
func TestPackRow(t *testing.T) {
	for _, c := range []struct{ row, want string }{
		{"ABBC", "\x00A\x81B\x00C"},
		{"A", "\x00A"},
		{"AA", "\x81A"},
		{"ABCD", "\x03ABCD"},
		{"ABCCCD", "\x01AB\x82C\x00D"},
	} {
		if got := string(pack([]byte(c.row), 1)); got != c.want {
			t.Errorf("%q: %q, want %q", c.row, got, c.want)
		}
	}
	long := bytes.Repeat([]byte{9}, 300)
	if got := pack(long, 1); !bytes.Equal(got, []byte{0xff, 9, 0xff, 9, 0xab, 9}) {
		t.Errorf("300 of a pixel: % x", got)
	}
	lit := make([]byte, 200)
	for i := range lit {
		lit[i] = byte(i)
	}
	if got := pack(lit, 1); got[0] != 127 || got[129] != 71 || len(got) != 202 {
		t.Errorf("200 literals: % x", got[:4])
	}
}

// FuzzOpen: any file is read or refused, without a panic, within the
// memory it reserves.
func FuzzOpen(f *testing.F) {
	for _, m := range testutil.Images(7, 5) {
		var b bytes.Buffer
		if err := Encode(&b, testutil.Chopped(m, 2)); err == nil {
			f.Add(b.Bytes())
		}
	}
	h := make([]byte, 18)
	h[2], h[16], h[17] = 10, 24, 0 // compressed, bottom up
	binary.LittleEndian.PutUint16(h[12:], 3)
	binary.LittleEndian.PutUint16(h[14:], 2)
	f.Add(append(h, 0x85, 1, 2, 3))
	dir := f.TempDir() // one for every input: making one each is slow
	f.Fuzz(func(t *testing.T, data []byte) {
		env := pipeline.NewEnv(4<<20, dir)
		src, err := Open(bytes.NewReader(data), int64(len(data)), env)
		if err != nil {
			return
		}
		for {
			if _, err := src.Next(); err != nil {
				break
			}
		}
		src.Close()
		if env.Budget.Used() != 0 {
			t.Fatalf("%d bytes reserved", env.Budget.Used())
		}
	})
}

// pack is packRow of a row without its padding.
func pack(row []byte, bpp int) []byte {
	return packRow(nil, append(row[:len(row):len(row)], make([]byte, rowPad)...), len(row)/bpp, bpp)
}

// TestPackRowSame: the packets are those of packing with a look at each
// pair of pixels as TgaRleEncode takes it, whatever the bytes of a pixel.
func TestPackRowSame(t *testing.T) {
	naive := func(row []byte, bpp int) (out []byte) {
		w := len(row) / bpp
		eq := func(i int) bool { return bytes.Equal(row[i*bpp:(i+1)*bpp], row[(i+1)*bpp:(i+2)*bpp]) }
		for x := 0; x < w; {
			s, last := x, x
			maxL := min(s+127, w-1)
			run := x+1 < w && eq(x)
			if x+1 < w {
				for last++; last < maxL && eq(last) == run; last++ {
				}
				if !run && last < maxL {
					last--
				}
			}
			if run {
				out = append(append(out, 0x80|byte(last-s)), row[s*bpp:(s+1)*bpp]...)
			} else {
				out = append(append(out, byte(last-s)), row[s*bpp:(last+1)*bpp]...)
			}
			x = last + 1
		}
		return out
	}
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 3000 {
		bpp := []int{1, 3, 4}[n%3]
		w := 1 + r.IntN(700)
		row := make([]byte, 0, w*bpp)
		stay := r.IntN(8) // out of 8: long runs, or few
		var px [4]byte
		for range w {
			if r.IntN(8) >= stay {
				px[r.IntN(bpp)] = byte(r.Uint32())
			}
			row = append(row, px[:bpp]...)
		}
		if got, want := pack(row, bpp), naive(row, bpp); !bytes.Equal(got, want) {
			t.Fatalf("%d pixels of %d bytes: %d bytes, want %d", w, bpp, len(got), len(want))
		}
	}
}
