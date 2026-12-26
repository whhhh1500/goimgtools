package watermark

// boxClamp is the mean of v (rows of w) over the (2r+1)^2 window around
// each place, the edges repeated.
func boxClamp(v []float64, w, h, r int) []float64 {
	return boxClampInto(make([]float64, len(v)), make([]float64, len(v)), v, w, h, r)
}

// boxClampInto is boxClamp written to out, by way of tmp (both at least as
// long as v and apart from it and from each other).
func boxClampInto(out, tmp, v []float64, w, h, r int) []float64 {
	out, tmp = out[:len(v)], tmp[:len(v)]
	n := float64(2*r + 1)
	for y := range h {
		row := v[y*w : y*w+w]
		var s float64
		for i := -r; i <= r; i++ {
			s += row[max(0, min(i, w-1))]
		}
		t := tmp[y*w:][:w]
		x := 0
		for ; x < min(r, w); x++ {
			t[x] = s / n
			s += row[min(w-1, x+r+1)] - row[0]
		}
		if m := w - r - 1; x < m {
			in, gone, o := row[x+r+1:][:m-x], row[x-r:][:m-x], t[x:][:m-x]
			for i, v := range in {
				o[i] = s / n
				s += v - gone[i]
			}
			x = m
		}
		for ; x < w; x++ {
			t[x] = s / n
			s += row[w-1] - row[x-r]
		}
	}
	// Down, some columns at a time.
	const cols = 64
	for x0 := 0; x0 < w; x0 += cols {
		m := min(cols, w-x0)
		var all [cols]float64
		sums := all[:m]
		line := func(y int) []float64 { return tmp[max(0, min(y, h-1))*w+x0:][:m] }
		for i := -r; i <= r; i++ {
			for x, t := range line(i) {
				sums[x] += t
			}
		}
		for y := range h {
			o, in, gone := out[y*w+x0:][:m], line(y+r+1), line(y-r)
			x := 0
			if k := m &^ 3; useSIMD && k > 0 {
				slide64SIMD(&o[0], &sums[0], &in[0], &gone[0], n, k)
				x = k
			}
			for ; x < m; x++ {
				o[x] = sums[x] / n
				sums[x] += in[x] - gone[x]
			}
		}
	}
	return out
}

// boxClampInPlace is boxClamp of float32 values, written over them (sums
// in double precision), with storage for r+2 rows besides.
func boxClampInPlace(v []float32, w, h, r int) {
	n := float64(2*r + 1)
	line := make([]float32, w)
	for y := range h {
		row := v[y*w : y*w+w]
		copy(line, row)
		var s float64
		for i := -r; i <= r; i++ {
			s += float64(line[max(0, min(i, w-1))])
		}
		for x := range w {
			row[x] = float32(s / n)
			s += float64(line[min(w-1, x+r+1)]) - float64(line[max(0, x-r)])
		}
	}
	// Down, a row after another: the rows written over that are still in
	// the window are kept in a ring.
	keep := make([]float32, (r+1)*w)
	old := func(y int) []float32 { return keep[y%(r+1)*w:][:w] }
	sums := make([]float64, w)
	for i := -r; i <= r; i++ {
		for x, t := range v[max(0, min(i, h-1))*w:][:w] {
			sums[x] += float64(t)
		}
	}
	for y := range h {
		row := v[y*w:][:w]
		copy(old(y), row)
		in := old(y)
		if k := min(h-1, y+r+1); k > y {
			in = v[k*w:][:w]
		}
		slide(row, sums, in, old(max(0, y-r)), n)
	}
}

// slide is out = sums / n, and then the sums with the row in and without
// the row gone (which out is not).
func slide(out []float32, sums []float64, in, gone []float32, n float64) {
	w := len(out)
	sums, in, gone = sums[:w], in[:w], gone[:w]
	x := 0
	if m := w &^ 7; useSIMD && m > 0 {
		slideSIMD(&out[0], &sums[0], &in[0], &gone[0], n, m)
		x = m
	}
	for ; x < w; x++ {
		out[x] = float32(sums[x] / n)
		sums[x] += float64(in[x]) - float64(gone[x])
	}
}
