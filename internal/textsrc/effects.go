package textsrc

import (
	"image"
	"math"

	"github.com/whhhh1500/goimgtools/internal/pixels"
)

// dilate writes into dst the coverage of src grown by radius pixels in
// every direction: each pixel becomes the largest value within that
// distance. It is how an outline is made from the shape of the text.
// dst and src have the same size; tmp is scratch space of one row's worth
// of bytes times three.
func dilate(dst, src *image.Alpha, radius float64, tmp []uint8) {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	clear(dst.Pix)
	if w == 0 {
		return
	}
	for dy := 0; float64(dy) <= radius && dy < h; dy++ {
		// Half the width of the disk at this distance from its centre row
		// (no more than reaches every pixel of a row from any other).
		half := min(int(math.Floor(math.Sqrt(math.Max(0, float64(radius*radius)-float64(dy*dy)))+1e-9)), w-1)
		row := tmp[:w+2*half]
		for sy := 0; sy < h; sy++ {
			clear(row[:half])
			copy(row[half:], src.Pix[sy*src.Stride:][:w])
			clear(row[half+w:])
			rowMax(row, half)
			// The rows this far above and below it.
			for _, y := range [2]int{sy - dy, sy + dy} {
				if y >= 0 && y < h {
					out := dst.Pix[y*dst.Stride:][:w]
					pixels.Max(out, out, row)
				}
				if dy == 0 {
					break
				}
			}
		}
	}
}

// rowMax makes each value of row but the last 2*half the largest of it and
// the 2*half after it: first of twice as many in each pass, then of two such
// runs that together are as long as it takes.
func rowMax(row []uint8, half int) {
	n, have := 2*half+1, 1
	for ; 2*have < n; have *= 2 {
		m := len(row) - have
		pixels.Max(row[:m], row, row[have:])
	}
	if k := n - have; k > 0 {
		m := len(row) - k
		pixels.Max(row[:m], row, row[k:])
	}
}

// blur softens the coverage in m with a box of the given radius run twice
// in each direction, which is close to a Gaussian. tmp is scratch space of
// max(width, height) bytes.
func blur(m *image.Alpha, radius int, tmp []uint8) {
	if radius <= 0 {
		return
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	for pass := 0; pass < 2; pass++ {
		for y := 0; y < h; y++ {
			boxLine(m.Pix[y*m.Stride:], 1, w, radius, tmp)
		}
		for x := 0; x < w; x++ {
			boxLine(m.Pix[x:], m.Stride, h, radius, tmp)
		}
	}
}

// boxLine replaces the n values p[0], p[step], ... by the mean of the
// 2*radius+1 values around each (values outside count as zero).
func boxLine(p []uint8, step, n, radius int, tmp []uint8) {
	for i := 0; i < n; i++ {
		tmp[i] = p[i*step]
	}
	k := 2*radius + 1
	// A sum over k, rounded, by a multiplication: exact while the sum times
	// k is below 2^40 (the sum is at most 256k).
	const shift = 40
	inv := (1<<shift + uint64(k) - 1) / uint64(k)
	sum := k / 2
	for _, v := range tmp[:min(radius, n)] {
		sum += int(v)
	}
	at := 0
	put := func(from, to int, enter, leave bool) {
		for i := from; i < to; i++ {
			if enter {
				sum += int(tmp[i+radius])
			}
			if leave {
				sum -= int(tmp[i-radius-1])
			}
			if k < 1<<15 {
				p[at] = uint8(uint64(sum) * inv >> shift)
			} else {
				p[at] = uint8(sum / k)
			}
			at += step
		}
	}
	// The values enter up to n-radius and leave from radius+1 on.
	in, out := max(n-radius, 0), min(radius+1, n)
	put(0, min(in, out), true, false)
	if in < out {
		put(in, out, false, false)
	} else {
		put(out, in, true, true)
	}
	put(max(in, out), n, false, true)
}
