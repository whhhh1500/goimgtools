package metric

// Levels are the lowest and highest level of each channel of a row of NRGBA
// pixels, the sums of its levels and of their squares.
type Levels struct {
	Min, Max    [4]uint8
	Sum, Square [4]uint64
}

// LevelsOf returns the levels of a row.
func LevelsOf(row []uint8) Levels {
	l := Levels{Min: [4]uint8{255, 255, 255, 255}}
	if useSIMD {
		// At most 65536 pixels a run, whose sums fit 32 bits.
		for n := len(row) / 4 &^ 7; n > 0; n = len(row) / 4 &^ 7 {
			n = min(n, 65536)
			levelsSIMD(&l, &row[0], n)
			row = row[4*n:]
		}
	}
	for ; len(row) >= 4; row = row[4:] {
		for c, v := range row[:4] {
			l.Min[c], l.Max[c] = min(l.Min[c], v), max(l.Max[c], v)
			l.Sum[c] += uint64(v)
			l.Square[c] += uint64(v) * uint64(v)
		}
	}
	return l
}

// Differences is how two rows of NRGBA pixels differ, pixels that are fully
// transparent in both counted as the same: in how many pixels, by how much
// at most, and the sums of the squares over red, green and blue, and over
// alpha.
type Differences struct {
	Pixels, Most, Color, Alpha uint64
}

// DifferencesOf compares two rows as long as each other.
func DifferencesOf(a, b []uint8) (d Differences) {
	b = b[:len(a)]
	if n := len(a) / 4 &^ 7; useSIMD && n > 0 {
		differSIMD(&d, &a[0], &b[0], n)
		a, b = a[4*n:], b[4*n:]
	}
	for x := 0; x+3 < len(a); x += 4 {
		p, q := a[x:x+4:x+4], b[x:x+4:x+4]
		if p[0] == q[0] && p[1] == q[1] && p[2] == q[2] && p[3] == q[3] || p[3] == 0 && q[3] == 0 {
			continue
		}
		d.Pixels++
		for c, v := range p {
			diff := uint64(max(v, q[c]) - min(v, q[c]))
			d.Most = max(d.Most, diff)
			if c < 3 {
				d.Color += diff * diff
			} else {
				d.Alpha += diff * diff
			}
		}
	}
	return d
}

// Laplacian puts in dst, at each place of mid, its neighbours' sum (up and
// down the rows above and below, a row's ends their own neighbours) less
// four times its own level, plus 1020: 0 to 2040.
func Laplacian(dst []uint16, up, mid, down []uint8) {
	w := len(mid)
	dst, up, down = dst[:w], up[:w], down[:w]
	at := func(x int) {
		l := int(up[x]) + int(down[x]) + int(mid[max(x-1, 0)]) + int(mid[min(x+1, w-1)]) - 4*int(mid[x])
		dst[x] = uint16(l + 1020)
	}
	if w == 0 {
		return
	}
	at(0)
	x := 1
	if n := (w - 2) &^ 15; useSIMD && n > 0 {
		laplaceSIMD(&dst[1], &up[1], &mid[1], &down[1], n)
		x += n
	}
	for ; x < w; x++ {
		at(x)
	}
}

// Bins are the pixels of a picture by the four leading bits of their red,
// green and blue: of each bin the sums of the three and the count.
type Bins [1 << 12][4]uint64

// Add counts a row of opaque pixels.
func (b *Bins) Add(row []uint8) {
	n := len(row) / 4
	if useSIMD && n > 0 {
		binsSIMD(b, &row[0], n)
		return
	}
	for x := 0; x+3 < len(row); x += 4 {
		p := row[x : x+4 : x+4]
		b.One(p[0], p[1], p[2])
	}
}

// One counts a pixel.
func (b *Bins) One(red, green, blue uint8) {
	k := &b[int(red)>>4<<8|int(green)>>4<<4|int(blue)>>4]
	k[0] += uint64(red)
	k[1] += uint64(green)
	k[2] += uint64(blue)
	k[3]++
}
