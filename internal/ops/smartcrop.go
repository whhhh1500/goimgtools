package ops

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"

	"github.com/whhhh1500/goimgtools/internal/resize"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// What a smart crop keeps (libvips' VIPS_INTERESTING_*).
const (
	InterestingEntropy   = 1 + iota // the part with the most detail
	InterestingAttention            // the part that draws the eye
)

// SmartCrop crops src to w x h (each at most src's side) where what it
// shows is most interesting, by libvips' smartcrop method (sharp's
// strategy.entropy and strategy.attention):
//
//   - InterestingEntropy takes slices off the sides in up to eight steps
//     (along the side that has more to lose), each time the one of the two
//     opposite slices whose levels say less: the lower entropy of their
//     histograms, all channels counted together.
//   - InterestingAttention shrinks the image to 32 x 32 and scores each
//     place for edges (a Laplacian of the luminance Y, times 5), skin
//     tones (how near the direction of its XYZ colour is to that of skin,
//     from smartcrop.js) and redness (L*a*b* a*), the last two where Y is
//     above 5; it blurs the scores over about a tenth of the crop and
//     centres the crop on the best.
//
// The whole of src is kept (in a temporary file beyond its share of the
// memory limit) while the place is chosen; colours are scored multiplied by
// alpha, as libvips does, so that what is hidden does not count.
func SmartCrop(src pipeline.Source, w, h, mode int) (pipeline.Source, error) {
	b := src.Bounds()
	if w < 1 || h < 1 || w > b.Dx() || h > b.Dy() {
		return nil, errors.New("goimgtools: smart crop area outside the image")
	}
	if mode != InterestingEntropy && mode != InterestingAttention {
		return nil, errors.New("goimgtools: unknown smart crop")
	}
	sc := &scorer{b: b, row: image.NewRGBA(image.Rect(0, 0, b.Dx(), 1)), channels: 4}
	switch {
	case src.ColorModel() == color.GrayModel:
		sc.channels = 1
	case pipeline.IsOpaque(src):
		sc.channels = 3
	}
	in := src
	var shrunk *blockMeans
	if mode == InterestingAttention {
		// The image is shrunk as it goes by.
		shrunk = newBlockMeans(sc)
		in = &watched{Source: src, see: shrunk.add}
	}
	rec, err := pipeline.Record(in)
	if err != nil {
		return nil, err
	}
	var left, top int
	if mode == InterestingEntropy {
		sc.rec = rec
		left, top, err = sc.entropyCrop(w, h)
	} else {
		left, top = attentionCrop(shrunk.blocks, b.Dx(), b.Dy(), w, h)
	}
	var again, out pipeline.Source
	if err == nil {
		again, err = rec.Source()
	}
	if err == nil {
		if out, err = Crop(again, left, top, w, h); err != nil {
			again.Close()
		}
	}
	if err != nil {
		rec.Close()
		return nil, err
	}
	return &cropped{Source: out, src: src, rec: rec}, nil
}

// watched is a source whose strips see is shown as they are read.
type watched struct {
	pipeline.Source
	see func(strip image.Image)
}

func (w *watched) Opaque() bool { return pipeline.IsOpaque(w.Source) }

func (w *watched) Next() (image.Image, error) {
	m, err := w.Source.Next()
	if err == nil {
		w.see(m)
	}
	return m, err
}

// cropped is the part of the recorded image a smart crop keeps.
type cropped struct {
	pipeline.Source
	src pipeline.Source
	rec *pipeline.Recording
}

func (c *cropped) Opaque() bool { return pipeline.IsOpaque(c.Source) }

func (c *cropped) Close() error {
	c.Source.Close()
	c.rec.Close()
	return c.src.Close()
}

// scorer reads the image for a smart crop, a row at a time, as 8-bit
// colours multiplied by alpha.
type scorer struct {
	rec      *pipeline.Recording
	b        image.Rectangle
	row      *image.RGBA
	channels int // counted: 1 grey, 3 colour, 4 colour and alpha
}

// rgba returns the pixels x0..x1 of row y (from the image's corner) of
// strip m, which holds it.
func (s *scorer) rgba(m image.Image, y, x0, x1 int) []uint8 {
	r := image.Rect(x0, 0, x1, 1)
	draw.Draw(s.row, r, m, s.b.Min.Add(image.Pt(x0, y)), draw.Src)
	return s.row.Pix[4*x0 : 4*x1]
}

// levelCounts counts the levels of each channel.
type levelCounts [4][256]int

func (l *levelCounts) add(p []uint8, channels int) {
	switch channels {
	case 1:
		for i := 0; i+3 < len(p); i += 4 {
			l[0][p[i]]++
		}
	case 3:
		for i := 0; i+3 < len(p); i += 4 {
			l[0][p[i]]++
			l[1][p[i+1]]++
			l[2][p[i+2]]++
		}
	default:
		for i := 0; i+3 < len(p); i += 4 {
			l[0][p[i]]++
			l[1][p[i+1]]++
			l[2][p[i+2]]++
			l[3][p[i+3]]++
		}
	}
}

// entropy is libvips' vips_hist_entropy of the histogram of an area:
// -sum p*log2(p) over the levels of all channels, p each count over the
// count of all.
func (l *levelCounts) entropy(area, channels int) float64 {
	total := float64(area * channels)
	e := 0.0
	for c := range channels {
		for _, n := range l[c] {
			if n > 0 {
				p := float64(n) / total
				e -= float64(p * math.Log2(p))
			}
		}
	}
	return e
}

// entropies are those of two areas as large as each other, given from the
// image's corner, in one pass over it.
func (s *scorer) entropies(a, b image.Rectangle) (ea, eb float64, err error) {
	src, err := s.rec.Source()
	if err != nil {
		return 0, 0, err
	}
	defer src.Close()
	var la, lb levelCounts
	for end := max(a.Max.Y, b.Max.Y); ; {
		m, err := src.Next()
		if err != nil {
			if err == io.EOF {
				err = io.ErrUnexpectedEOF
			}
			return 0, 0, err
		}
		sb := m.Bounds().Sub(s.b.Min)
		for y := sb.Min.Y; y < sb.Max.Y; y++ {
			if y >= a.Min.Y && y < a.Max.Y {
				la.add(s.rgba(m, y, a.Min.X, a.Max.X), s.channels)
			}
			if y >= b.Min.Y && y < b.Max.Y {
				lb.add(s.rgba(m, y, b.Min.X, b.Max.X), s.channels)
			}
		}
		if sb.Max.Y >= end {
			break
		}
	}
	area := a.Dx() * a.Dy()
	return la.entropy(area, s.channels), lb.entropy(area, s.channels), nil
}

// entropyCrop is libvips' vips_smartcrop_entropy.
func (s *scorer) entropyCrop(tw, th int) (left, top int, err error) {
	W, H := s.b.Dx(), s.b.Dy()
	maxSlice := max(int(math.Ceil(float64(W-tw)/8)), int(math.Ceil(float64(H-th)/8)))
	for W > tw || H > th {
		if sw := min(W-tw, maxSlice); sw > 0 {
			l, r, err := s.entropies(image.Rect(left, top, left+sw, top+H), image.Rect(left+W-sw, top, left+W, top+H))
			if err != nil {
				return 0, 0, err
			}
			W -= sw
			if l < r {
				left += sw
			}
		}
		if sh := min(H-th, maxSlice); sh > 0 {
			t, bo, err := s.entropies(image.Rect(left, top, left+W, top+sh), image.Rect(left, top+H-sh, left+W, top+H))
			if err != nil {
				return 0, 0, err
			}
			H -= sh
			if t < bo {
				top += sh
			}
		}
	}
	return left, top, nil
}

// smartGrid is the side attentionCrop scores the image at.
const smartGrid = 32

// blockMeans averages an image over blocks of a whole number of pixels, the
// first step of shrinking it to smartGrid a side as libvips' resize does it
// (half the scale or less), from strips in order.
type blockMeans struct {
	s      *scorer
	sx, sy int
	blocks *image.NRGBA
	acc    []uint64
}

func newBlockMeans(s *scorer) *blockMeans {
	const n = smartGrid
	W, H := s.b.Dx(), s.b.Dy()
	sx, sy := max(1, W/(2*n)), max(1, H/(2*n))
	bw, bh := max(1, int(math.Round(float64(W)/float64(sx)))), max(1, int(math.Round(float64(H)/float64(sy))))
	return &blockMeans{s: s, sx: sx, sy: sy, blocks: image.NewNRGBA(image.Rect(0, 0, bw, bh)), acc: make([]uint64, 3*bw)}
}

func (m *blockMeans) add(strip image.Image) {
	W, H := m.s.b.Dx(), m.s.b.Dy()
	bw, bh := m.blocks.Rect.Dx(), m.blocks.Rect.Dy()
	sb := strip.Bounds().Sub(m.s.b.Min)
	for y := sb.Min.Y; y < min(sb.Max.Y, bh*m.sy); y++ {
		// The last row stands for those the last blocks want beyond it.
		times := 1
		if y == H-1 {
			times = max(1, bh*m.sy-y)
		}
		p := m.s.rgba(strip, y, 0, W)
		for bx := range bw {
			var r, g, b uint64
			x1 := (bx + 1) * m.sx
			for x := bx * m.sx; x < x1; x++ {
				q := p[4*min(x, W-1):][:4]
				r, g, b = r+uint64(q[0]), g+uint64(q[1]), b+uint64(q[2])
			}
			a := m.acc[3*bx:][:3]
			a[0] += r * uint64(times)
			a[1] += g * uint64(times)
			a[2] += b * uint64(times)
		}
		if done := y + times; done%m.sy == 0 {
			for bx := range bw {
				d := m.blocks.Pix[m.blocks.PixOffset(bx, done/m.sy-1):][:4]
				for c := range 3 {
					d[c] = uint8(math.Round(float64(m.acc[3*bx+c]) / float64(m.sx*m.sy)))
				}
				d[3] = 255
			}
			clear(m.acc)
		}
	}
}

// attentionCrop is libvips' vips_smartcrop_attention, of a W x H image
// averaged into blocks, shrunk to 32 x 32.
func attentionCrop(blocks *image.NRGBA, W, H, tw, th int) (left, top int) {
	const n = smartGrid
	bw, bh := blocks.Rect.Dx(), blocks.Rect.Dy()
	// Reduced the rest of the way with Lanczos3, 8 bits throughout.
	var grid image.Image = blocks
	if bw != n || bh != n {
		small, err := resize.Scale(pipeline.FromImage(blocks, nil), n, n, resize.Lanczos3)
		if err == nil {
			grid, err = pipeline.Collect(small)
			small.Close()
		}
		if err != nil {
			grid = blocks
		}
	}
	var sum [n * n][3]float64
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			c := color.NRGBAModel.Convert(grid.At(grid.Bounds().Min.X+min(x, grid.Bounds().Dx()-1), grid.Bounds().Min.Y+min(y, grid.Bounds().Dy()-1))).(color.NRGBA)
			sum[y*n+x] = [3]float64{float64(c.R), float64(c.G), float64(c.B)}
		}
	}
	// XYZ (D65, Y of white 100), and the scores. Every product is
	// rounded before it is added (see blendOf), so that the crop does not
	// depend on the processor.
	var Y, score [n * n]float64
	var X, Z [n * n]float64
	for k := range sum {
		r, g, b := srgbLinear(sum[k][0]/255), srgbLinear(sum[k][1]/255), srgbLinear(sum[k][2]/255)
		X[k] = 100 * (float64(0.4124*r) + float64(0.3576*g) + float64(0.1805*b))
		Y[k] = 100 * (float64(0.2126*r) + float64(0.7152*g) + float64(0.0722*b))
		Z[k] = 100 * (float64(0.0193*r) + float64(0.1192*g) + float64(0.9505*b))
	}
	at := func(x, y int) float64 { return math.Trunc(Y[max(0, min(y, n-1))*n+max(0, min(x, n-1))]) }
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			k := y*n + x
			// Edges: a Laplacian of Y in whole numbers, times 5.
			edge := math.Abs(5 * (float64(4*at(x, y)) - at(x-1, y) - at(x+1, y) - at(x, y-1) - at(x, y+1)))
			score[k] = edge
			if Y[k] <= 5 {
				continue
			}
			// Skin: the direction of the XYZ colour against skin's.
			m := math.Sqrt(float64(X[k]*X[k]) + float64(Y[k]*Y[k]) + float64(Z[k]*Z[k]))
			dx, dy, dz := X[k]/m-0.78, Y[k]/m-0.57, Z[k]/m-0.44
			score[k] += 100 - float64(100*math.Sqrt(float64(dx*dx)+float64(dy*dy)+float64(dz*dz)))
			// Saturation as libvips counts it: the a* of L*a*b*.
			score[k] += labA(X[k], Y[k], Z[k])
		}
	}
	// Blurred over about a tenth of the crop, at the scale of the grid.
	sigma := math.Max(math.Hypot(float64(tw)*n/float64(W), float64(th)*n/float64(H))/10, 1)
	blurred := gaussGrid(score[:], n, sigma)
	best, bx, by := math.Inf(-1), 0, 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if v := blurred[y*n+x]; v > best {
				best, bx, by = v, x, y
			}
		}
	}
	ax, ay := bx*W/n, by*H/n
	left = max(0, min(ax-tw/2, W-tw))
	top = max(0, min(ay-th/2, H-th))
	return left, top
}

// labA is the a* of an XYZ colour (D65, Y of white 100).
func labA(x, y, z float64) float64 {
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (float64(24389.0/27*t) + 16) / 116
	}
	return 500 * (f(x/95.047) - f(y/100))
}

// gaussGrid blurs an n x n grid with a Gaussian of sigma, the edges
// repeated; the mask reaches as far as its weight is 0.2 or more of the
// centre's, as libvips' gaussmat does by default.
func gaussGrid(v []float64, n int, sigma float64) []float64 {
	r := 0
	for float64(r+1)*float64(r+1) <= 2*sigma*sigma*math.Log(5) {
		r++
	}
	k := make([]float64, 2*r+1)
	total := 0.0
	for i := range k {
		d := float64(i - r)
		k[i] = math.Exp(-d * d / (2 * sigma * sigma))
		total += k[i]
	}
	for i := range k {
		k[i] /= total
	}
	tmp := make([]float64, len(v))
	out := make([]float64, len(v))
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			s := 0.0
			for i, w := range k {
				s += float64(w * v[y*n+max(0, min(x+i-r, n-1))])
			}
			tmp[y*n+x] = s
		}
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			s := 0.0
			for i, w := range k {
				s += float64(w * tmp[max(0, min(y+i-r, n-1))*n+x])
			}
			out[y*n+x] = s
		}
	}
	return out
}

// srgbLinear is the linear light of an sRGB value from 0 to 1.
func srgbLinear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}
