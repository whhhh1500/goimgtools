package adler

import (
	"hash/adler32"
	"math/rand/v2"
	"testing"
)

// TestSame: the checksum is hash/adler32's, for any length, also of the
// largest bytes, and written in pieces.
func TestSame(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	noise, high := make([]byte, 40000), make([]byte, 40000)
	for i := range noise {
		noise[i], high[i] = uint8(r.Uint32()), 255
	}
	for _, p := range [][]byte{noise, high} {
		for n := 0; n <= len(p); n += 1 + n/9 {
			if got, want := Checksum(p[:n]), adler32.Checksum(p[:n]); got != want {
				t.Fatalf("%d bytes: %08x, want %08x", n, got, want)
			}
		}
		d := New()
		for q := p; len(q) > 0; {
			k := min(len(q), r.IntN(7000))
			d.Write(q[:k])
			q = q[k:]
		}
		if want := adler32.Checksum(p); d.Sum32() != want {
			t.Fatalf("in pieces: %08x, want %08x", d.Sum32(), want)
		}
		if d.Reset(); d.Sum32() != 1 {
			t.Fatal("not reset")
		}
	}
	// From sums as large as they get.
	want := adler32.New()
	want.Write(high)
	want.Write(high[:5552])
	sum := Update(uint32(mod-1)<<16|(mod-1), high[:most])
	a, b := uint64(mod-1), uint64(mod-1)
	for range most {
		a += 255
		b += a
	}
	if sum != uint32(b%mod)<<16|uint32(a%mod) {
		t.Fatalf("from the largest sums: %08x", sum)
	}
}
