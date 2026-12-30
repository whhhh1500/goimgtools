package pixels

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"math/rand/v2"
	"testing"
)

// TestBlend: Combine, Paint, Over, Flatten, Reverse and Transpose against
// their descriptions (Over against image/draw itself), for rows of any
// length, with every alpha, writing nothing past the row.
func TestBlend(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	bytesOf := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = uint8(r.Uint32())
		}
		return b
	}
	same := func(what string, n int, got, want []byte) {
		t.Helper()
		if !bytes.Equal(got, want) {
			t.Fatalf("%s, %d pixels: not the bytes it should be", what, n)
		}
	}
	for round := range 600 {
		n := round % 75
		a, b := bytesOf(4*n+40), bytesOf(4*n)
		for _, and := range []bool{true, false} {
			for size := max(0, 4*n-3); size <= 4*n; size++ {
				got, want := bytes.Clone(a), bytes.Clone(a)
				for i := range size {
					if and {
						want[i] &= b[i]
					} else {
						want[i] |= b[i]
					}
				}
				Combine(got[:size], got[:size], b[:size], and)
				same("Combine", n, got, want)
			}
		}

		// In place, and from further on in the same memory.
		for _, far := range []int{0, 1, 5, 33} {
			got, want := bytes.Clone(a), bytes.Clone(a)
			m := max(0, 4*n-round%4)
			for i := range m {
				want[i] = max(a[i], a[i+far])
			}
			Max(got[:m], got, got[far:])
			same("Max", n, got, want)
		}

		// Mostly opaque, so that Paint stops at any place.
		px := bytes.Clone(a)
		for i := 3; i < len(px); i += 4 {
			if r.IntN(40) != 0 {
				px[i] = 255
			}
		}
		c, alpha := [3]byte(bytesOf(3)), uint8(round)
		want := bytes.Clone(px)
		left := 4 * n
		for i := 0; i < 4*n && px[i+3] == 255; i += 4 {
			for q := range 3 {
				want[i+q] = uint8((int(c[q])*int(alpha) + int(px[i+q])*(255-int(alpha)) + 127) / 255)
			}
			left -= 4
		}
		if rest := Paint(px[:4*n], c, alpha); len(rest) != left {
			t.Fatalf("Paint of %d pixels left %d bytes, want %d", n, len(rest), left)
		}
		same("Paint", n, px, want)

		src := bytesOf(4 * n)
		for i := 0; i < len(src); i += 4 {
			switch r.IntN(4) {
			case 0:
				clear(src[i : i+4])
			case 1:
				src[i+3] = 255
			}
			for q := range 3 {
				if round%3 != 0 { // else colours above their alpha, which should not be
					src[i+q] = min(src[i+q], src[i+3])
				}
			}
		}
		if round%5 == 0 {
			clear(src[:len(src)/8*4]) // a run of nothing
		}
		got, want := bytes.Clone(a), bytes.Clone(a)
		rect := image.Rect(0, 0, n, 1)
		draw.Draw(&image.RGBA{Pix: want[:4*n], Stride: 4 * n, Rect: rect}, rect,
			&image.RGBA{Pix: src, Stride: 4 * n, Rect: rect}, image.Point{}, draw.Over)
		Over(got[:4*n], src)
		same("Over", n, got, want)

		for _, src := range [][]byte{src, b} {
			got, want = bytes.Clone(a), bytes.Clone(a)
			draw.Draw(&image.RGBA{Pix: want[:4*n], Stride: 4 * n, Rect: rect}, rect,
				&image.NRGBA{Pix: src, Stride: 4 * n, Rect: rect}, image.Point{}, draw.Over)
			OverNRGBA(got[:4*n], src)
			same("OverNRGBA", n, got, want)
		}

		got, want = bytes.Clone(a), bytes.Clone(a)
		for i := 0; i < 4*n; i += 4 {
			for q := range 3 {
				want[i+q] = uint8((int(b[i+q])*int(b[i+3]) + int(c[q])*(255-int(b[i+3]))) / 255)
			}
			want[i+3] = 255
		}
		Flatten(got[:4*n], b, c)
		same("Flatten", n, got, want)

		got, want = bytes.Clone(a), bytes.Clone(a)
		for i := range n {
			copy(want[4*i:4*i+4], b[4*(n-1-i):])
		}
		Reverse(got[:4*n], b)
		same("Reverse", n, got, want)
	}

	// Transpose, with either stride turned round, and rows further apart
	// than they are long.
	for _, n := range []int{8, 16, 40} {
		for _, flip := range []int{0, 1, 2, 3} {
			const pad = 12
			sstride, dstride := 4*n+pad, 4*TransposeRows+pad
			src := bytesOf(TransposeRows * sstride)
			got := bytesOf(n * dstride)
			want := bytes.Clone(got)
			s0, d0, ss, ds := 0, 0, sstride, dstride
			if flip&1 != 0 {
				s0, ss = (TransposeRows-1)*sstride, -sstride
			}
			if flip&2 != 0 {
				d0, ds = (n-1)*dstride, -dstride
			}
			done := Transpose(got, src, d0, s0, ds, ss, n)
			if done != 0 && done != n {
				t.Fatalf("Transpose did %d of %d pixels", done, n)
			}
			for y := range TransposeRows {
				for x := range done {
					copy(want[d0+x*ds+4*y:][:4], src[s0+y*ss+4*x:])
				}
			}
			same("Transpose", n, got, want)
		}
	}
}

// TestBlendAll: every colour, alpha and value under them through Paint,
// Flatten and Over, whose divisions are multiplications.
func TestBlendAll(t *testing.T) {
	px, src := make([]byte, 4*256), make([]byte, 4*256)
	for a := range 256 {
		for c := range 256 {
			for v := range 256 {
				px[4*v], px[4*v+1], px[4*v+2], px[4*v+3] = uint8(v), uint8(v), uint8(v), 255
				src[4*v], src[4*v+1], src[4*v+2], src[4*v+3] = uint8(c), 0, uint8(v), uint8(a)
			}
			over, plain := bytes.Clone(px), bytes.Clone(px)
			OverNRGBA(plain, src)
			Paint(px, [3]byte{uint8(c), uint8(c), 0}, uint8(a))
			Over(over, src)
			for v := range 256 {
				if w := uint8((c*a + v*(255-a) + 127) / 255); px[4*v] != w || px[4*v+3] != 255 {
					t.Fatalf("Paint %d at %d over %d: %d, want %d", c, a, v, px[4*v], w)
				}
				m := uint32(0xffff-a*0x101) * 0x101
				if w := uint8((uint32(v)*m/0xffff + uint32(c)*0x101) >> 8); over[4*v] != w {
					t.Fatalf("Over %d at %d over %d: %d, want %d", c, a, v, over[4*v], w)
				}
				if w := uint8((uint32(v)*m/0xffff + uint32(c*a*0x101)/0xff) >> 8); plain[4*v] != w {
					t.Fatalf("OverNRGBA %d at %d over %d: %d, want %d", c, a, v, plain[4*v], w)
				}
			}
			for v := range 256 {
				px[4*v], px[4*v+3] = uint8(v), uint8(a)
			}
			Flatten(over, px, [3]byte{uint8(c)})
			for v := range 256 {
				if w := uint8((v*a + c*(255-a)) / 255); over[4*v] != w || over[4*v+3] != 255 {
					t.Fatalf("Flatten %d at %d on %d: %d, want %d", v, a, c, over[4*v], w)
				}
			}
		}
	}
}

// TestYCbCr: every colour comes out as color.YCbCrToRGB makes it, whatever
// the number of pixels, and nothing is written past them.
func TestYCbCr(t *testing.T) {
	if !useSIMD {
		if YCbCr(nil, nil, nil, nil, false) {
			t.Error("did it without the instructions")
		}
		return
	}
	check := func(y, cb, cr []byte, half bool) {
		t.Helper()
		dst := bytes.Repeat([]byte{77}, 4*len(y)+8)
		if !YCbCr(dst, y, cb, cr, half) {
			t.Fatal("not done")
		}
		for x := range y {
			c := x
			if half {
				c /= 2
			}
			r, g, b := color.YCbCrToRGB(y[x], cb[c], cr[c])
			if got := [4]byte(dst[4*x:]); got != [4]byte{r, g, b, 255} {
				t.Fatalf("%d pixels, half %v: %d, %d, %d gives %v, want %d %d %d", len(y), half, y[x], cb[c], cr[c], got, r, g, b)
			}
		}
		if !bytes.Equal(dst[4*len(y):], bytes.Repeat([]byte{77}, 8)) {
			t.Fatalf("%d pixels, half %v: wrote past the end", len(y), half)
		}
	}
	y, cb, cr := make([]byte, 256), make([]byte, 256), make([]byte, 256)
	for i := range y {
		y[i] = byte(i)
	}
	for b := range 256 {
		for r := range 256 {
			for i := range cb {
				cb[i], cr[i] = byte(b), byte(r)
			}
			check(y, cb, cr, false)
		}
	}
	for i := range cb {
		cb[i], cr[i] = byte(i*37), byte(i*91+5)
	}
	for n := range 40 {
		check(y[100:100+n], cb[:n], cr[:n], false)
		check(y[100:100+n], cb[:(n+1)/2], cr[:(n+1)/2], true)
	}
}
