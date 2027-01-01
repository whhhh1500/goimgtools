package watermark

import "sync"

// The spectrum of a picture, whose pixels have no imaginary part, is the
// same at (-y, -x) as at (y, x), conjugated: only its first columns are
// worked out and kept, 0 to w/2 and a few more, in rows of halfRow(w), and
// what is asked for further right is read from its mirror place. So are the
// maps made of it.

// halfMore is how many columns past w/2-1 a half map has: those needed so
// that the place to the right of any it is read at is there too, and that
// whole vectors fit.
const halfMore = 8

func halfRow(w int) int { return w/2 + halfMore }

// fftHalf is the first halfRow(w) columns of the 2-D DFT of an h x w array of
// real numbers, both sides powers of two and w at least 32: fill puts row y
// into dst, cleared for it, for y below rows, and the rows after are zeros.
// It is written to a, cleared by the caller, with the bits fft2Par gives.
func fftHalf(a []complex64, rows, h, w int, fill func(dst []complex64, y int), par Parallel) {
	const n = fftCols
	q := halfRow(w)
	if par == nil {
		par = inTurn
	}
	pw := planOf(w)
	const share = 32 // rows a share at a time
	// The rows' working storage goes from one share to the next that
	// wants it: as many as work at a time are made, not one a share.
	var mu sync.Mutex
	var spare [][2][]complex64
	par((rows+share-1)/share, func(i int) {
		var b, buf []complex64
		mu.Lock()
		if k := len(spare); k > 0 {
			b, buf = spare[k-1][0], spare[k-1][1]
			spare = spare[:k-1]
		}
		mu.Unlock()
		if b == nil {
			if b = make([]complex64, n*w); useSIMD {
				buf = make([]complex64, n*w)
			}
		}
		defer func() {
			mu.Lock()
			spare = append(spare, [2][]complex64{b, buf})
			mu.Unlock()
		}()
		for y0 := i * share; y0 < min(rows, (i+1)*share); y0 += n {
			clear(b)
			k := min(n, rows-y0)
			for y := range k {
				fill(b[y*w:][:w], y0+y)
			}
			if useSIMD {
				pw.rowsAt(b, buf, 0, w, false)
			}
			for y := range k {
				if !useSIMD {
					pw.transform(b[y*w:], false)
				}
				copy(a[(y0+y)*q:][:q], b[y*w:])
			}
		}
	})
	columns(a, h, q, false, par, nil)
}

// inTurn is a Parallel that shares nothing.
func inTurn(n int, fn func(i int)) {
	for i := range n {
		fn(i)
	}
}

// around is row y of the half map v of an h x w one, any integer, with the r
// columns before it and r+1 after it (ext is halfRow(w)+2r+1 long).
func around(ext, v []float32, y, w, h, r int) {
	q := halfRow(w)
	y = mod(y, h)
	copy(ext[r:], v[y*q:][:q])
	back := v[mod(-y, h)*q:][:q]
	for i := 1; i <= r; i++ {
		ext[r-i] = back[i]
	}
	for i := 0; i <= r; i++ {
		ext[r+q+i] = back[w-q-i]
	}
}

// boxHalf is boxWrap of the half map v of an h x w one, into out: at most
// 2r+2 rows of the first pass at a time.
func boxHalf(out, v []float32, w, h, r int) []float32 {
	q := halfRow(w)
	out = out[:q*h]
	n := float64(2*r + 1)
	ring := 2*r + 2
	rows := make([]float32, ring*q)
	ext := make([]float32, q+2*r+1)
	// row is the first pass of row k (any integer, wrapping round), kept in
	// the ring by k.
	row := func(k int) []float32 { return rows[(k+r)%ring*q:][:q] }
	pass := func(k int) {
		around(ext, v, k, w, h, r)
		var s float64
		for _, u := range ext[:2*r+1] {
			s += float64(u)
		}
		dst, in := row(k), ext[2*r+1:]
		in = in[:len(dst)]
		for x, gone := range ext[:len(dst)] {
			dst[x] = float32(s / n)
			s += float64(in[x]) - float64(gone)
		}
	}
	sums := make([]float64, q)
	for k := -r; k <= r; k++ {
		pass(k)
		for x, t := range row(k) {
			sums[x] += float64(t)
		}
	}
	for y := range h {
		// Row y-r leaves, y+r+1 comes in (into the slot of y-r-1).
		pass(y + r + 1)
		slide(out[y*q:][:q], sums, row(y+r+1), row(y-r), n)
	}
	return out
}

// maxHalf is maxWrap3 of the half map v of an h x w one, into out, three
// rows of the first pass at a time.
func maxHalf(out, v []float32, w, h int) []float32 {
	q := halfRow(w)
	out = out[:q*h]
	rows := make([]float32, 3*q)
	ext := make([]float32, q+3)
	row := func(k int) []float32 { return rows[(k+1)%3*q:][:q] }
	pass := func(k int) {
		around(ext, v, k, w, h, 1)
		dst := row(k)
		for x := range dst {
			e := ext[x:][:3]
			dst[x] = max(e[0], e[1], e[2])
		}
	}
	pass(-1)
	pass(0)
	for y := range h {
		pass(y + 1)
		a, b, c := row(y-1), row(y), row(y+1)
		o := out[y*q:][:q]
		for x := range o {
			o[x] = max(a[x], b[x], c[x])
		}
	}
	return out
}

// halfAt is place (y, x), any integers, of the h x w map m is the half map
// of.
func halfAt(m []float32, w, h, y, x int) float32 {
	y, x = y&(h-1), x&(w-1)
	if x > w/2 {
		y, x = -y&(h-1), w-x
	}
	return m[y*halfRow(w)+x]
}

// medianHalf is median of the h x w map m is the half map of; spare is
// scratch.
func medianHalf(m []float32, w, h int, spare []float32) float64 {
	n := w * h
	step := max(1, n/200000)
	k := (n + step - 1) / step
	if len(spare) < k {
		spare = make([]float32, k)
	}
	spare = spare[:k]
	for i := range spare {
		at := i * step
		spare[i] = halfAt(m, w, h, at/w, at%w)
	}
	var mid [1]float32
	ranked(mid[:], spare, 1, []int{k / 2})
	return float64(mid[0])
}
