package watermark

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// eachWay runs f with the SIMD passes, where there are any, and without.
func eachWay(t *testing.T, f func(t *testing.T)) {
	was := useSIMD
	defer func() { useSIMD = was }()
	t.Run("go", func(t *testing.T) { useSIMD = false; f(t) })
	if was {
		t.Run("simd", func(t *testing.T) { useSIMD = true; f(t) })
	}
}

// transformNaive is a 2-D DFT of rows, then columns, one line at a time.
func transformNaive(a []complex64, h, w int, inverse bool) {
	pw, ph := newFFTPlan(w), newFFTPlan(h)
	for y := range h {
		pw.transform(a[y*w:], inverse)
	}
	col := make([]complex64, h)
	for x := range w {
		for y := range h {
			col[y] = a[y*w+x]
		}
		ph.transform(col, inverse)
		for y := range h {
			a[y*w+x] = col[y]
		}
	}
}

// TestTransformSame: fft2 (eight lines at a time where it can) and fft32
// give the bits of the transform a line at a time.
func TestTransformSame(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	eachWay(t, func(t *testing.T) {
		for _, s := range [][2]int{{2, 4}, {8, 8}, {4, 32}, {32, 4}, {32, 32}, {64, 128}, {128, 64}, {16, 512}} {
			h, w := s[0], s[1]
			for _, inverse := range []bool{false, true} {
				a := make([]complex64, h*w)
				for i := range a {
					a[i] = complex(float32(r.NormFloat64()), float32(r.NormFloat64()))
				}
				want := slices.Clone(a)
				transformNaive(want, h, w, inverse)
				if h == localBlock && w == localBlock {
					got := slices.Clone(a)
					fft32(got, make([]complex64, fftCols*localBlock), planOf(localBlock), inverse)
					if !slices.Equal(got, want) {
						t.Errorf("fft32, inverse %v: not the same", inverse)
					}
				}
				if inverse {
					k := 1 / float32(h*w)
					for i, v := range want {
						want[i] = complex(real(v)*k, imag(v)*k)
					}
				}
				for _, par := range []Parallel{nil, func(n int, fn func(int)) {
					for i := n - 1; i >= 0; i-- {
						fn(i)
					}
				}} {
					got := slices.Clone(a)
					fft2Par(got, h, w, inverse, par)
					if !slices.Equal(got, want) {
						t.Errorf("%dx%d, inverse %v, par %v: not the same", h, w, inverse, par != nil)
					}
				}
			}
		}
	})
}

// foldNaive folds r (rows of w) by m a pixel at a time.
func foldNaive(r []float32, w int, m *mapping, g rect) []float64 {
	acc, cnt := make([]float64, ns*ns), make([]float64, ns*ns)
	for y := g.y0; y < g.y1; y++ {
		for x := g.x0; x < g.x1; x++ {
			a, b := m.at(float64(y)+0.5, float64(x)+0.5)
			ia := min(int((a-math.Floor(a))*ns), ns-1)
			ib := min(int((b-math.Floor(b))*ns), ns-1)
			if ia < 0 || ib < 0 {
				continue
			}
			acc[ia*ns+ib] += float64(r[y*w+x])
			cnt[ia*ns+ib]++
		}
	}
	for i := range acc {
		if cnt[i] > 0 {
			acc[i] /= cnt[i]
		}
	}
	return acc
}

// TestFoldSame: a fold is the one made a pixel at a time, by affine
// mappings, perspective ones and one gone wild (no numbers on a line).
func TestFoldSame(t *testing.T) {
	const w, h = 301, 97
	r := rand.New(rand.NewPCG(3, 4))
	d := &detector{w: w, h: h, r: make([]float32, w*h)}
	for i := range d.r {
		d.r[i] = float32(r.NormFloat64())
	}
	eachWay(t, func(t *testing.T) {
		for i, m := range []mapping{
			affine(mat2{{0.0131, -0.002}, {0.0017, 0.0129}}, 0.3, -0.7),
			affine(mat2{{-1.7, 0.4}, {0.31, 1.9}}, -5, 3),
			{{0.011, 0.001, 0.2}, {-0.001, 0.012, 0.1}, {0.0004, -0.0007, 1.1}},
			{{0.011, 0.001, 0.2}, {-0.001, 0.012, 0.1}, {0, 1, -10.5}},
			{{math.NaN(), 0, 0}, {0, 1, 0}, {0, 0, 1}},
			affine(mat2{{math.Inf(1), 0}, {0, 1}}, 0, 0),
		} {
			for _, g := range []rect{d.all(), {h / 2, 0, h, w}, {0, w / 2, h, w}, {5, 7, 6, 10}} {
				if got, want := d.fold(&m, g), foldNaive(d.r, w, &m, g); !slices.Equal(got, want) {
					t.Errorf("mapping %d, %v: not the same", i, g)
				}
			}
		}
	})
}

// whitenNaive is localWhiten as it is described, a pixel at a time.
func whitenNaive(y []float32, w, h int, floor float64) []float32 {
	const bs, hop, n = localBlock, localBlock / 2, localBlock * localBlock
	var win [bs]float64
	for i := range win {
		win[i] = math.Sin(float64(math.Pi*(float64(i)+0.5)) / bs)
	}
	rows, cols := (h+hop-1)/hop+1, (w+hop-1)/hop+1
	// The transform of blocks c and c + 1, and their smoothed magnitudes.
	load := func(by, c int) (a []complex64, sm [2][n]float32) {
		var blk [2][n]float32
		for p := range min(2, cols-c) {
			bx := (c+p)*hop - hop
			var mean float64
			for j := range bs {
				for i := range bs {
					v := y[mirror(by+j, h)*w+mirror(bx+i, w)]
					blk[p][j*bs+i] = v
					mean += float64(v)
				}
			}
			mean = float64(mean / n)
			for j := range bs {
				for i := range bs {
					v := float64(blk[p][j*bs+i]) - mean
					blk[p][j*bs+i] = float32(float64(float64(v*win[j]) * win[i]))
				}
			}
		}
		a = make([]complex64, n)
		for i := range a {
			a[i] = complex(blk[0][i], blk[1][i])
		}
		transformNaive(a, bs, bs, false)
		for p := range 2 {
			mag := make([]float32, n)
			for f := range a {
				g := (bs-f/bs)%bs*bs + (bs-f%bs)%bs
				re, im := real(a[f])+real(a[g]), imag(a[f])-imag(a[g])
				if p == 1 {
					re, im = imag(a[f])+imag(a[g]), real(a[g])-real(a[f])
				}
				mag[f] = float32(math.Sqrt(float64(float32(re*re) + float32(im*im))))
			}
			at := func(y, x int) float32 { return mag[mod(y, bs)*bs+mod(x, bs)] }
			line := func(y, x int) float32 { return at(y, x-1) + at(y, x) + at(y, x+1) }
			for j := range bs {
				for i := range bs {
					sm[p][j*bs+i] = (line(j-1, i) + line(j, i) + line(j+1, i)) / 9
				}
			}
		}
		return a, sm
	}
	var base [n]float32
	if floor > 0 {
		var total [n]float64
		cnt := 0
		for k := 0; k < rows; k += 2 {
			var sum [n]float64
			for c := 0; c < cols; c += 2 {
				_, sm := load(k*hop-hop, c)
				for p := range min(2, cols-c) {
					for f, v := range sm[p] {
						sum[f] += float64(v)
					}
					cnt++
				}
			}
			for f, v := range sum {
				total[f] += v
			}
		}
		for f := range base {
			base[f] = float32(float64(floor*total[f]) / float64(cnt))
		}
	}
	out := make([]float32, w*h)
	for parity := range 2 {
		for k := parity; k < rows; k += 2 {
			by := k*hop - hop
			for c := 0; c < cols; c += 2 {
				a, sm := load(by, c)
				b := make([]complex64, n)
				for f := range a {
					g := (bs-f/bs)%bs*bs + (bs-f%bs)%bs
					zr, zi, gr, gi := real(a[f]), imag(a[f]), real(a[g]), imag(a[g])
					sx, sy := sm[0][f]+base[f]+1e-9, sm[1][f]+base[f]+1e-9
					xr, xi, yr, yi := (zr+gr)/sx, (zi-gi)/sx, (zi+gi)/sy, (gr-zr)/sy
					b[f] = complex(xr-yi, xi+yr)
				}
				b[0] = 0
				transformNaive(b, bs, bs, true)
				for p := range min(2, cols-c) {
					bx := (c+p)*hop - hop
					for j := range bs {
						for i := range bs {
							yy, xx := by+j, bx+i
							if yy < 0 || yy >= h || xx < 0 || xx >= w {
								continue
							}
							v := real(b[j*bs+i])
							if p == 1 {
								v = imag(b[j*bs+i])
							}
							out[yy*w+xx] = float32(float64(out[yy*w+xx]) + float64(float64(float64(v)*win[j])*win[i]))
						}
					}
				}
			}
		}
	}
	return out
}

// TestWhitenSame: localWhiten gives the bits of whitenNaive.
func TestWhitenSame(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	eachWay(t, func(t *testing.T) {
		for _, s := range [][2]int{{33, 47}, {150, 101}, {160, 96}, {177, 64}} {
			w, h := s[0], s[1]
			y := make([]float32, w*h)
			for i := range y {
				y[i] = float32(90 + 40*math.Sin(float64(i%w)/9) + float64(9*r.NormFloat64()))
			}
			d := &detector{w: w, h: h}
			for _, floor := range []float64{0, 1} {
				if got, want := d.localWhiten(y, floor), whitenNaive(y, w, h, floor); !slices.Equal(got, want) {
					t.Errorf("%dx%d, floor %g: not the same", w, h, floor)
				}
			}
		}
	})
}

// TestRankedSame: ranked finds what sorting does, and aboveSIMD's classes
// are those of the edges.
func TestRankedSame(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for _, n := range []int{1, 2, 13, 999, 70001} {
		for kind := range 5 {
			v := make([]float32, n)
			for i := range v {
				switch kind {
				case 0:
					v[i] = float32(math.Abs(r.NormFloat64()))
				case 1:
					v[i] = float32(r.NormFloat64())
				case 2:
					v[i] = float32(r.IntN(3))
				case 3: // close to one another
					v[i] = 1 + float32(r.IntN(3000))/(1<<23)
				case 4:
					if v[i] = float32(r.ExpFloat64()); r.IntN(5) == 0 {
						v[i] = float32(math.NaN())
					}
				}
			}
			for _, step := range []int{1, 7} {
				var s []float32
				for i := 0; i < n; i += step {
					s = append(s, v[i])
				}
				slices.Sort(s)
				at := make([]int, classes-1)
				want := make([]float32, len(at))
				for c := range at {
					at[c] = (c + 1) * len(s) / classes
					want[c] = s[at[c]]
				}
				got := make([]float32, len(at))
				ranked(got, v, step, at)
				if !slices.EqualFunc(got, want, func(a, b float32) bool { return a == b || a != a && b != b }) {
					t.Errorf("%d numbers of kind %d, step %d: %v, sorted %v", n, kind, step, got, want)
				}
			}
		}
	}
	const w, h = 123, 71
	eachWay(t, func(t *testing.T) {
		d := &detector{w: w, h: h, r: make([]float32, w*h)}
		for i := range d.r {
			d.r[i] = float32(r.NormFloat64() * float64(i%w))
		}
		e := make([]float32, w*h)
		for i, v := range d.r {
			e[i] = float32(float64(v) * float64(v))
		}
		boxNaive(e, w, h, 8)
		var s []float32
		for i := 0; i < len(e); i += 7 {
			s = append(s, e[i])
		}
		slices.Sort(s)
		for i, c := range d.classOf() {
			want := 0
			for k := range classes - 1 {
				if s[(k+1)*len(s)/classes] < e[i] {
					want++
				}
			}
			if int(c) != want {
				t.Fatalf("place %d: class %d, want %d", i, c, want)
			}
		}
	})
}

// boxNaive is boxClampInPlace a line at a time.
func boxNaive(v []float32, w, h, r int) {
	n := float64(2*r + 1)
	pass := func(count, step int, at func(i int) *float32) {
		line := make([]float32, count)
		for i := range line {
			line[i] = *at(i)
		}
		var s float64
		for i := -r; i <= r; i++ {
			s += float64(line[max(0, min(i, count-1))])
		}
		for i := range count {
			*at(i) = float32(s / n)
			s += float64(line[min(count-1, i+r+1)]) - float64(line[max(0, i-r)])
		}
	}
	for y := range h {
		pass(w, 1, func(i int) *float32 { return &v[y*w+i] })
	}
	for x := range w {
		pass(h, w, func(i int) *float32 { return &v[i*w+x] })
	}
}

// TestBoxInPlace: boxClampInPlace gives the bits of boxNaive.
func TestBoxInPlace(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	eachWay(t, func(t *testing.T) {
		for _, s := range [][3]int{{1, 1, 3}, {5, 40, 8}, {61, 3, 3}, {61, 44, 3}, {64, 80, 8}} {
			v := make([]float32, s[0]*s[1])
			for i := range v {
				v[i] = float32(r.ExpFloat64())
			}
			want := slices.Clone(v)
			boxNaive(want, s[0], s[1], s[2])
			boxClampInPlace(v, s[0], s[1], s[2])
			if !slices.Equal(v, want) {
				t.Errorf("%v: not the same", s)
			}
		}
	})
}

// TestSampleSame: many places at once and one at a time, and by hand.
func TestSampleSame(t *testing.T) {
	const w, h, n = 64, 32, 403
	r := rand.New(rand.NewPCG(11, 12))
	// A map the same at (-y, -x) as at (y, x), and its half.
	m, half := make([]float32, w*h), make([]float32, halfRow(w)*h)
	for i := range m {
		m[i] = float32(r.ExpFloat64())
		m[mod(-(i/w), h)*w+mod(-(i%w), w)] = m[i]
	}
	for y := range h {
		copy(half[y*halfRow(w):][:halfRow(w)], m[y*w:])
	}
	eachWay(t, func(t *testing.T) {
		all := make([]float64, 5*n)
		f := &refs{all[:n], all[n : 2*n], all[2*n : 3*n], all[3*n : 4*n], all[4*n:]}
		for i := range n {
			f.fy[i], f.fx[i] = 3*r.Float64()-1.5, 3*r.Float64()-1.5
		}
		f.fy[0], f.fx[0], f.fy[1], f.fx[1] = 0, 0, -1.0/h, -1.0/w
		for i, got := range f.sample(half, w, h) {
			y, x := f.fy[i]*h, f.fx[i]*w
			y0, x0 := math.Floor(y), math.Floor(x)
			at := func(a, b int) float64 { return float64(m[mod(int(y0)+a, h)*w+mod(int(x0)+b, w)]) }
			dy, dx := y-y0, x-x0
			a := float64(at(0, 0)*(1-dx)) + float64(at(0, 1)*dx)
			b := float64(at(1, 0)*(1-dx)) + float64(at(1, 1)*dx)
			if want := float64(a*(1-dy)) + float64(b*dy); got != want {
				t.Errorf("at %g, %g: %g, want %g", f.fy[i], f.fx[i], got, want)
			}
		}
	})
}

// TestBoxClampSame: boxClampInto gives the bits of the passes a line at a
// time.
func TestBoxClampSame(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	eachWay(t, func(t *testing.T) {
		for _, s := range [][3]int{{1, 1, 2}, {3, 9, 4}, {9, 3, 4}, {10, 10, 4}, {131, 44, 4}, {200, 9, 2}} {
			w, h, r0 := s[0], s[1], s[2]
			v, n := make([]float64, w*h), float64(2*r0+1)
			for i := range v {
				v[i] = r.NormFloat64()
			}
			want := slices.Clone(v)
			pass := func(count int, at func(i int) *float64) {
				line := make([]float64, count)
				for i := range line {
					line[i] = *at(i)
				}
				var sum float64
				for i := -r0; i <= r0; i++ {
					sum += line[max(0, min(i, count-1))]
				}
				for i := range count {
					*at(i) = sum / n
					sum += line[min(count-1, i+r0+1)] - line[max(0, i-r0)]
				}
			}
			for y := range h {
				pass(w, func(i int) *float64 { return &want[y*w+i] })
			}
			for x := range w {
				pass(h, func(i int) *float64 { return &want[i*w+x] })
			}
			if got := boxClamp(v, w, h, r0); !slices.Equal(got, want) {
				t.Errorf("%v: not the same", s)
			}
		}
	})
}

// TestCorrSame: corr is the product of the spectra, transformed back, in
// deviations from its mean, whichever way it is worked out.
func TestCorrSame(t *testing.T) {
	r := rand.New(rand.NewPCG(15, 16))
	d := &detector{p: newPatterns(NewKey("k"))}
	f := make([]float64, ns*ns)
	for i := range f {
		f[i] = r.NormFloat64()
	}
	var first []float64
	eachWay(t, func(t *testing.T) {
		c := slices.Clone(d.corr(f, 1))
		if first == nil {
			first = c
		}
		if !slices.Equal(c, first) {
			t.Error("not the same")
		}
		// peak, near a place and anywhere.
		for _, at := range [][3]int{{0, 0, 0}, {3, 125, 6}, {64, 64, 9}} {
			best, by, bx := math.Inf(-1), 0, 0
			for i, v := range c {
				dy, dx := mod(i/ns-at[0]+ns/2, ns)-ns/2, mod(i%ns-at[1]+ns/2, ns)-ns/2
				if v > best && (at[2] == 0 || dy*dy+dx*dx <= at[2]*at[2]) {
					best, by, bx = v, i/ns, i%ns
				}
			}
			if z, y, x := peak(c, at[0], at[1], at[2]); z != best || y != by || x != bx {
				t.Errorf("peak near %v: %g at %d, %d, want %g at %d, %d", at, z, y, x, best, by, bx)
			}
		}
	})
}
