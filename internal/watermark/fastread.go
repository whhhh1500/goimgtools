package watermark

import (
	"math"
	"unsafe"
)

const (
	// fastWin is the side of the windows of the picture FastReader works on:
	// two of the mark's tiles each way.
	fastWin = 2 * fastSide
	// fastAcross is the most windows side by side in a band of the picture,
	// and fastMost the most looked at in all. (Of the 24 Kodak photographs
	// saved as JPEG 30 one window reads 6, two 17, four 23 and twelve all;
	// as WebP 60 10, 20, 22 and 24.)
	fastAcross = 4
	fastMost   = 12
	// fastFrom is the least the sync pattern must stand out by, in
	// deviations, for a reading to be tried, as elsewhere (see align).
	fastFrom = 4.5
)

// FastReader looks for a fast mark (FastMarker) in the brightness of a
// picture that has been neither resized nor turned. It takes windows of the
// picture one after another, whitens each as the blind mark's reader does
// (see residual), finds where the tiles start and adds the tiles up,
// weighed (see foldWeighed), over the windows so far; what it holds does not
// grow with the windows, nor with the picture.
type FastReader struct {
	k       Key
	h       int
	ww      int // the windows' width
	wins    int // how many side by side
	left    [fastAcross]int
	band    []uint8 // the last fastWin rows of each, window after window
	class   []uint8
	y, done int // rows taken, windows looked at

	ref, sync    [N * N]float32
	sp           *spread
	slab         []float32        // the window; the decoder's storage after
	z            []complex64      // ns x ns, the end of slab's memory
	plain        [ns * ns]float32 // the windows' residuals folded
	sum          [ns * ns]float32 // and weighed, the tiles starting at at
	cover        [ns * ns]float32 // the weights
	at           int
	avg, folded  [N * N]float32
	fft          detector // its buffer for the transforms
	wh           *whitener
	lay          [localBlock * fastWin]float32 // the rows of blocks being added up
	rows         [2*8 + 1][fastWin]float32     // squares, for boxes
	trel         trellis[float32]
	basis, total block
}

// FastReaderBytes is about what a FastReader holds.
const FastReaderBytes = int64(fastAcross+1)*fastWin*fastWin + 8*(fastWin*fastWin/2+ns*ns) + int64(unsafe.Sizeof(FastReader{})) + 64<<10

// NewFastReader prepares to read the mark made with k from a picture of
// w x h pixels.
func NewFastReader(k Key, w, h int) *FastReader {
	r := &FastReader{k: k, h: h, at: -1, ww: min(w, fastWin), wh: newWhitener()}
	r.wins = max(1, min(fastAcross, (w-16+fastWin-1)/fastWin))
	for i := range r.wins {
		if w >= r.wins*r.ww {
			r.left[i] = (w-r.wins*r.ww)/2 + i*r.ww
		} else { // spread to both edges
			r.left[i] = i * (w - r.ww) / (r.wins - 1)
		}
	}
	r.band, r.class = make([]uint8, r.wins*r.ww*fastWin), make([]uint8, r.ww*fastWin)
	all := make([]complex64, fastWin*fastWin/2+ns*ns)
	r.z = all[fastWin*fastWin/2:]
	r.slab = unsafe.Slice((*float32)(unsafe.Pointer(&all[0])), 2*len(all))
	// The patterns are worked out in the memory of the windows.
	p := new(patterns)
	p.draw(k, unsafe.Slice((*float64)(unsafe.Pointer(&all[0])), len(all))[:tileRoom])
	for i := range r.ref {
		r.ref[i], r.sync[i] = float32(p.refPat[i]), float32(p.sync[i])
	}
	r.sp = newSpread(k)
	return r
}

// Windows is how many pieces of each row are read (see Piece).
func (r *FastReader) Windows() int { return r.wins }

// Piece is where the brightness of the next row (0 to 255) goes, from column
// x on, for window i.
func (r *FastReader) Piece(i int) (x int, to []uint8) {
	return r.left[i], r.band[(i*fastWin+r.y%fastWin)*r.ww:][:r.ww]
}

// Next is for when the pieces of a row are in: the mark, if it is read with
// this row, and whether to go on when it is not.
func (r *FastReader) Next() (payload []byte, found, more bool) {
	r.y++
	if r.y%fastWin != 0 && r.y != r.h {
		return nil, false, true
	}
	rows := min(r.h, fastWin)
	// A last band of a few rows would tell nothing new.
	if last := (r.y-1)%fastWin + 1; last >= 16 || r.y == rows {
		// From the middle on.
		for i := 0; i < r.wins && r.done < fastMost; i++ {
			r.done++
			if payload, found = r.window((r.wins/2+i)%r.wins, r.y-rows, rows); found {
				return payload, true, false
			}
		}
	}
	return nil, false, r.y < r.h && r.done < fastMost
}

// window looks at window i of the rows from top on.
func (r *FastReader) window(i, top, rows int) ([]byte, bool) {
	w, h := r.ww, rows
	v, band := r.slab[:w*h], r.band[i*fastWin*w:][:fastWin*w]
	for j := range h {
		in := band[(top+j)%fastWin*w:][:w]
		for x, l := range in {
			v[j*w+x] = float32(l)
		}
	}
	x0, y0, class := r.left[i], top, r.class[:w*h]
	r.whiten(v, w, h, localFloorFirst)
	r.even(v, w, h)
	r.whiten(v, w, h, localFloorSecond)
	r.classes(v, class, w, h)
	for j := range h {
		o := r.plain[(y0+j)&(ns-1)*ns:][:ns]
		for x, l := range v[j*w:][:w] {
			o[(x0+x)&(ns-1)] += l
		}
	}
	at, z := r.place()
	if at != r.at {
		// The tiles start elsewhere than the windows before were added up by.
		r.at = at
		clear(r.sum[:])
		clear(r.cover[:])
	}
	r.weigh(v, class, w, h, x0, y0)
	if z < fastFrom {
		return nil, false
	}
	return r.decode()
}

// whiten is localWhiten in single precision and in place: once a row of
// blocks is done, the rows it was the last to read are written over. The
// last rows, which the blocks past the bottom edge read again mirrored, are
// kept aside, in the memory of z.
func (r *FastReader) whiten(y []float32, w, h int, floor float64) {
	const bs, hop, n = localBlock, localBlock / 2, localBlock * localBlock
	rows, cols := (h+hop-1)/hop+1, (w+hop-1)/hop+1
	f := blocks{w: w, h: h, cols: cols, plan: planOf(bs)}
	var win [bs]float32
	for i := range f.win {
		f.win[i] = math.Sin(float64(math.Pi*(float64(i)+0.5)) / bs)
		win[i] = float32(f.win[i])
	}
	s := r.wh
	from := max(0, h-bs)
	tail := r.slab[fastWin*fastWin:][:(h-from)*w]
	copy(tail, y[from*w:h*w])
	load := func(by, c int) {
		var mean [2]float64
		for p := range 2 {
			if c+p == cols {
				clear(s.blk[p][:])
				continue
			}
			bx := (c+p)*hop - hop
			var m float32
			for j := range bs {
				at, o := mirror(by+j, h), s.blk[p][j*bs:][:bs]
				src := y[at*w:][:w]
				if at >= from {
					src = tail[(at-from)*w:][:w]
				}
				if bx >= 0 && bx+bs <= w {
					copy(o, src[bx:bx+bs])
				} else {
					for i := range o {
						o[i] = src[mirror(bx+i, w)]
					}
				}
				var row float32
				for _, v := range o {
					row += v
				}
				m += row
			}
			mean[p] = float64(m) / n
		}
		s.spectra(&mean, &f)
	}
	clear(r.total[:])
	cnt := 0
	for k := 0; k < rows; k += 2 {
		for c := 0; c < cols; c += 2 {
			load(k*hop-hop, c)
			for p := range min(2, cols-c) {
				for i, v := range s.sm[p] {
					r.total[i] += v
				}
				cnt++
			}
		}
	}
	for i := range r.basis {
		r.basis[i] = float32(float64(floor*float64(r.total[i])) / float64(cnt))
	}
	lay := r.lay[:bs*w]
	clear(lay)
	for k := range rows {
		by := k*hop - hop
		for c := 0; c < cols; c += 2 {
			load(by, c)
			s.even(&r.basis)
			s.a[0] = 0
			fft32(s.a, s.col, f.plan, true)
			for p := range min(2, cols-c) {
				bx := (c+p)*hop - hop
				i0, i1 := max(0, -bx), min(bs, w-bx)
				if i0 >= i1 {
					continue
				}
				for j, g := range win {
					o, a, wi := lay[j*w+bx+i0:][:i1-i0], s.a[j*bs+i0:][:i1-i0], win[i0:][:i1-i0]
					if p == 0 {
						for i := range o {
							o[i] += float32(float32(real(a[i])*g) * wi[i])
						}
					} else {
						for i := range o {
							o[i] += float32(float32(imag(a[i])*g) * wi[i])
						}
					}
				}
			}
		}
		if by >= 0 {
			copy(y[by*w:min(by+hop, h)*w], lay)
		}
		copy(lay, lay[hop*w:])
		clear(lay[hop*w:])
	}
}

// boxes calls each with row j of v's squares averaged over (2rad+1) x
// (2rad+1), the edges repeated; v's row j may then be written over.
func (r *FastReader) boxes(v []float32, w, h, rad int, each func(j int, mean []float32)) {
	n := 2*rad + 1
	var cols, out [fastWin]float32
	row := func(j int) []float32 { return r.rows[j%n][:w] }
	take := func(j int) {
		o := row(j)
		for i, x := range v[j*w:][:w] {
			o[i] = float32(x * x)
		}
	}
	by := 1 / float32(n*n)
	for j := range h {
		if j == 0 {
			for i := 0; i <= min(rad, h-1); i++ {
				take(i)
			}
		} else if j+rad < h {
			take(j + rad)
		}
		clear(cols[:w])
		for i := j - rad; i <= j+rad; i++ {
			for x, q := range row(max(0, min(h-1, i))) {
				cols[x] += q
			}
		}
		var s float32
		for i := -rad; i <= rad; i++ {
			s += cols[max(0, min(w-1, i))]
		}
		for x := range w {
			out[x] = max(0, float32(s*by))
			s += cols[min(w-1, x+rad+1)] - cols[max(0, x-rad)]
		}
		each(j, out[:w])
	}
}

// level is a number's place on a scale of 8 steps to the octave from 2^-20
// on, 0 to 255, and levelOf the middle of place i.
func level(v float32) uint8 {
	return uint8(max(0, min(255, int(math.Float32bits(v)>>20)-levelZero)))
}

func levelOf(i int) float32 { return math.Float32frombits(uint32(i+levelZero)<<20 + 1<<19) }

const levelZero = (127 - 20) << 3

// even is evenOut, the median that of the levels.
func (r *FastReader) even(v []float32, w, h int) {
	var hist [256]int32
	r.boxes(v, w, h, evenRadius, func(_ int, m []float32) {
		for _, e := range m {
			hist[level(e)]++
		}
	})
	n, mid := 0, 0
	for ; mid < 255; mid++ {
		if n += int(hist[mid]); 2*n >= w*h {
			break
		}
	}
	med := float32(evenFloor * float32(math.Sqrt(float64(levelOf(mid)))))
	r.boxes(v, w, h, evenRadius, func(j int, m []float32) {
		o := v[j*w:][:w]
		for i, e := range m {
			o[i] /= float32(math.Sqrt(float64(e))) + med
		}
	})
}

// classes is classOf, by the levels of the energy.
func (r *FastReader) classes(v []float32, class []uint8, w, h int) {
	var hist [256]int32
	r.boxes(v, w, h, 8, func(j int, m []float32) {
		o := class[j*w:][:w]
		for i, e := range m {
			o[i] = level(e)
			hist[o[i]]++
		}
	})
	var of [256]uint8
	n := 0
	for i, c := range hist {
		of[i] = uint8(min(classes-1, (n+int(c)/2)*classes/(w*h)))
		n += int(c)
	}
	for i, l := range class {
		class[i] = of[l]
	}
}

// known is row i of what every tile has, as a fold samples it: the sync
// pattern, and the reference at ref.
func (r *FastReader) known(ref float32, i int, out *[ns]float32) {
	y, fy := (i+ns-1)/2, 0.75-float32(0.5*float32(i&1))
	y0, y1 := y&(N-1)*N, (y+1)&(N-1)*N
	at := func(x int) float32 {
		x &= N - 1
		s := float32(r.sync[y0+x]*(1-fy)) + float32(r.sync[y1+x]*fy)
		f := float32(r.ref[y0+x]*(1-fy)) + float32(r.ref[y1+x]*fy)
		return float32(wSync*s) + float32(ref*f)
	}
	a, b := at(N-1), at(0)
	for x := range N {
		c := at(x + 1)
		out[2*x] = float32(0.25*a) + float32(0.75*b)
		out[2*x+1] = float32(0.75*b) + float32(0.25*c)
		a, b = b, c
	}
}

// place finds where the tiles start, as corr and peak do, in deviations:
// the fold and what every tile has go through one transform, as its real
// and imaginary parts.
func (r *FastReader) place() (int, float64) {
	z := r.z
	var kn [ns]float32
	for y := range ns {
		r.known(corrRefWeight*wRef, y, &kn)
		for x, v := range kn {
			z[y*ns+x] = complex(r.plain[y*ns+x], v)
		}
	}
	r.fft.fft2(z, ns, ns, false)
	for i := range z {
		// The two spectra are F = (Z[f] + conj(Z[-f])) / 2 and K = (Z[f] -
		// conj(Z[-f])) / 2i: F conj(K), four times it.
		g := (-(i/ns)&(ns-1))*ns + -i&(ns-1)
		if g < i {
			continue
		}
		a, b := z[i], z[g]
		fr, fi := real(a)+real(b), imag(a)-imag(b)
		kr, ki := imag(a)+imag(b), real(b)-real(a)
		cr := float32(fr*kr) + float32(fi*ki)
		ci := float32(fi*kr) - float32(fr*ki)
		z[i], z[g] = complex(cr, ci), complex(cr, -ci)
	}
	r.fft.fft2(z, ns, ns, true)
	var mean, sq float64
	best := 0
	for i, v := range z {
		mean += float64(real(v))
		if real(v) > real(z[best]) {
			best = i
		}
	}
	mean = float64(mean / (ns * ns))
	for _, v := range z {
		d := float64(real(v)) - mean
		sq += float64(d * d)
	}
	return best, (float64(real(z[best])) - mean) / (math.Sqrt(sq/(ns*ns)) + 1e-30)
}

// weigh adds the window to the weighed fold: each class of places by its
// gain over its noise (see foldWeighed), measured on the window's pixels.
func (r *FastReader) weigh(v []float32, class []uint8, w, h, x0, y0 int) {
	sy, sx := r.at/ns, r.at%ns
	var kn [ns]float32
	var rr, rk, kk, n [16]float64
	for j := range h {
		r.known(wRef, (y0+j-sy)&(ns-1), &kn)
		cl := class[j*w:][:w]
		for i, l := range v[j*w:][:w] {
			c, k := cl[i]&15, kn[(x0+i-sx)&(ns-1)]
			rr[c] += float64(l * l)
			rk[c] += float64(l * k)
			kk[c] += float64(k * k)
			n[c]++
		}
	}
	var noise [classes]float64
	var floor float64
	for c := range noise {
		if kk[c] > 0 {
			noise[c] = max(0, (rr[c]-float64(rk[c]*rk[c])/kk[c])/n[c])
			floor += noise[c]
		}
	}
	floor /= 100 * classes
	var weight [16]float32
	found := false
	for c := range noise {
		if kk[c] > 0 && rk[c] > 0 && noise[c]+floor > 0 {
			weight[c] = float32(rk[c] / kk[c] / (noise[c] + floor))
			found = true
		}
	}
	if !found {
		for c := range weight {
			weight[c] = 1
		}
	}
	for j := range h {
		at := (y0 + j - sy) & (ns - 1) * ns
		sum, cover := r.sum[at:][:ns], r.cover[at:][:ns]
		cl := class[j*w:][:w]
		for i, l := range v[j*w:][:w] {
			g, x := weight[cl[i]&15], (x0+i-sx)&(ns-1)
			sum[x] += float32(g * l)
			cover[x] += g
		}
	}
}

// decode reads the payload from the weighed fold (see detector.decode),
// trying the likeliest listFirst sequences of every length.
func (r *FastReader) decode() ([]byte, bool) {
	a, kn := r.z[:N*N], r.z[N*N:2*N*N]
	var mean float64
	for i := range a {
		var s, n float32
		for _, o := range [sub * sub]int{0, 1, ns, ns + 1} {
			p := sub*(i/N)*ns + sub*(i%N) + o
			if c := r.cover[p]; c > 0 {
				s += r.sum[p] / c
				n += c
			}
		}
		a[i] = complex(s/(sub*sub), 0)
		kn[i] = complex(float32(wSync*r.sync[i])+float32(wRef*r.ref[i]), 0)
		r.folded[i] = n
		mean += float64(n)
	}
	mean /= N * N
	r.fft.matched(a, kn)
	chips := &r.avg
	for i, v := range a {
		chips[i] = real(v)
		if mean > 0 {
			chips[i] = float32(chips[i] * (r.folded[i] / float32(mean)))
		}
	}
	// The windows' memory for the decoder, whose storage for the longest
	// payload it just holds.
	const steps = 8*(MaxPayload+4) + constraint - 1
	r.trel.bm = r.slab[:steps<<rate]
	r.trel.alpha = r.slab[steps<<rate:][:(steps+1)*states]
	for n := 1; n <= MaxPayload; n++ {
		soft := r.folded[:codedLen(n)]
		clear(soft)
		for i, v := range chips {
			soft[int(r.sp.at[i])%len(soft)] += float32(v * float32(r.sp.sign[i]))
		}
		for _, bits := range forward(&r.trel, soft, 8*(n+4)).list(listFirst) {
			if p, ok := unframe(bits, r.k); ok {
				return p, true
			}
		}
	}
	return nil, false
}
