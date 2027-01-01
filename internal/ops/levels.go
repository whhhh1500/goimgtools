package ops

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// ---- levels: a table for the red, green and blue levels ----

// Levels maps the red, green and blue levels of src through lut, leaving
// transparency as it is (the colours are taken as they are, not
// multiplied by alpha). An opaque greyscale source stays greyscale.
func Levels(src pipeline.Source, lut *[256]uint8) pipeline.Source {
	t := *lut
	if pipeline.IsOpaque(src) && src.ColorModel() == color.GrayModel {
		return &grayLevels{src: src, env: pipeline.EnvOf(src), lut: t}
	}
	return pipeline.Map(src, func(strip *image.NRGBA) error {
		for i := 0; i+3 < len(strip.Pix); i += 4 {
			p := strip.Pix[i : i+4 : i+4]
			p[0], p[1], p[2] = t[p[0]], t[p[1]], t[p[2]]
		}
		return nil
	})
}

// GrayscaleLinear turns src into shades of grey as libvips' B_W does
// (sharp's greyscale), to the byte: see grey. An opaque source gives
// *image.Gray strips; transparency is kept.
func GrayscaleLinear(src pipeline.Source) pipeline.Source {
	if !pipeline.IsOpaque(src) {
		var lut [256]uint32
		for i := range lut {
			lut[i] = uint32(i) * 0x010101
		}
		return throughGrey(src, &lut)
	}
	if src.ColorModel() == color.GrayModel {
		return src // the grey of a grey is itself
	}
	return &grayOf{src: pipeline.Map(src, func(*image.NRGBA) error { return nil }), env: pipeline.EnvOf(src),
		f: labTables().greyRow}
}

// NegateAll turns every channel of src into its opposite, alpha too (an
// opaque source has no transparency to turn and keeps it).
func NegateAll(src pipeline.Source) pipeline.Source {
	if pipeline.IsOpaque(src) {
		return Levels(src, NegateLUT())
	}
	return pipeline.Map(src, func(strip *image.NRGBA) error {
		for i, v := range strip.Pix {
			strip.Pix[i] = 255 - v
		}
		return nil
	})
}

// NegateLUT turns every level into its opposite.
func NegateLUT() *[256]uint8 {
	var t [256]uint8
	for i := range t {
		t[i] = 255 - uint8(i)
	}
	return &t
}

// LinearLUT is a*v + b kept within 0 to 255, its fraction dropped, as
// libvips' linear to 8 bits (sharp's linear), which works in single
// precision: a and b made floats, the product rounded before b is added
// (on every processor). 1.3 as a float is a little less than 1.3, and
// 1.3*90 - 20 gives 96, not 97.
func LinearLUT(a, b float64) (*[256]uint8, error) {
	if math.IsNaN(a) || math.IsInf(a, 0) || math.IsNaN(b) || math.IsInf(b, 0) {
		return nil, errors.New("goimgtools: Linear takes finite numbers")
	}
	fa, fb := float32(a), float32(b)
	var t [256]uint8
	for i := range t {
		v := float32(fa*float32(i)) + fb
		if v != v { // a past the float range times 0
			v = 0
		}
		t[i] = uint8(max(0, min(255, v)))
	}
	return &t, nil
}

// GammaLUT is 255 * (v/255)^(1/g), as ImageMagick's -gamma: above 1
// brightens the middle levels, below darkens them, black and white stay.
func GammaLUT(g float64) (*[256]uint8, error) {
	if !(g > 0) || math.IsInf(g, 0) {
		return nil, errors.New("goimgtools: Gamma must be above 0")
	}
	var t [256]uint8
	for i := range t {
		t[i] = clampLevel(255 * math.Pow(float64(i)/255, 1/g))
	}
	return &t, nil
}

// Threshold makes src black and white, as sharp's threshold: pixels whose
// grey (the brightness of their linear light, as libvips' B_W) is level or
// more become white, the others black. An opaque source gives
// *image.Gray strips; transparency is kept.
func Threshold(src pipeline.Source, level int) pipeline.Source {
	t := labTables()
	var lut [256]uint8
	for i := max(0, min(level, 256)); i < 256; i++ {
		lut[i] = 255
	}
	if !pipeline.IsOpaque(src) {
		var c [256]uint32
		for i, v := range lut {
			c[i] = uint32(v) * 0x010101
		}
		return throughGrey(src, &c)
	}
	return &grayOf{src: pipeline.Map(src, func(*image.NRGBA) error { return nil }), env: pipeline.EnvOf(src),
		f: func(dst, pix []uint8) {
			t.greyRow(dst, pix)
			for i, v := range dst {
				dst[i] = lut[v]
			}
		}}
}

// grayOf makes *image.Gray strips of the NRGBA strips of a source, each
// row's greys worked out by f, or its channel ch when f is nil.
type grayOf struct {
	src      pipeline.Source
	env      *pipeline.Env
	f        func(dst, pix []uint8)
	ch       int
	buf      []uint8
	reserved int64
}

func (g *grayOf) Env() *pipeline.Env      { return g.env }
func (g *grayOf) Bounds() image.Rectangle { return g.src.Bounds() }
func (g *grayOf) ColorModel() color.Model { return color.GrayModel }
func (g *grayOf) Opaque() bool            { return true }

func (g *grayOf) Close() error {
	g.env.Budget.Release(g.reserved)
	g.reserved, g.buf = 0, nil
	return g.src.Close()
}

func (g *grayOf) Next() (image.Image, error) {
	s, err := g.src.Next()
	if err != nil {
		return nil, err
	}
	n := s.(*image.NRGBA)
	r := n.Rect
	need := int64(r.Dx()) * int64(r.Dy())
	if int64(len(g.buf)) < need {
		g.env.Budget.Release(g.reserved)
		g.reserved, g.buf = 0, nil
		if err := g.env.Budget.Reserve(need, "grey strip"); err != nil {
			return nil, err
		}
		g.reserved, g.buf = need, make([]uint8, need)
	}
	out := &image.Gray{Pix: g.buf[:need], Stride: r.Dx(), Rect: r}
	for y := 0; y < r.Dy(); y++ {
		sp := n.Pix[y*n.Stride:][:4*r.Dx()]
		d := out.Pix[y*r.Dx():][:r.Dx()]
		if g.f == nil {
			for x := range d {
				d[x] = sp[4*x+g.ch]
			}
			continue
		}
		g.f(d, sp)
	}
	return out, nil
}

func clampLevel(v float64) uint8 {
	return uint8(math.Round(max(0, min(255, v))))
}

// grayLevels is Levels for an opaque greyscale source.
type grayLevels struct {
	src      pipeline.Source
	env      *pipeline.Env
	lut      [256]uint8
	buf      []uint8
	reserved int64
}

func (g *grayLevels) Env() *pipeline.Env      { return g.env }
func (g *grayLevels) Bounds() image.Rectangle { return g.src.Bounds() }
func (g *grayLevels) ColorModel() color.Model { return color.GrayModel }
func (g *grayLevels) Opaque() bool            { return true }

func (g *grayLevels) Close() error {
	g.env.Budget.Release(g.reserved)
	g.reserved, g.buf = 0, nil
	return g.src.Close()
}

func (g *grayLevels) Next() (image.Image, error) {
	s, err := g.src.Next()
	if err != nil {
		return nil, err
	}
	r := s.Bounds()
	w := r.Dx()
	need := int64(w) * int64(r.Dy())
	if int64(len(g.buf)) < need {
		g.env.Budget.Release(g.reserved)
		g.reserved, g.buf = 0, nil
		if err := g.env.Budget.Reserve(need, "grey strip"); err != nil {
			return nil, err
		}
		g.reserved, g.buf = need, make([]uint8, need)
	}
	out := &image.Gray{Pix: g.buf[:need], Stride: w, Rect: r}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		d := out.Pix[(y-r.Min.Y)*w:][:w]
		if gs, ok := s.(*image.Gray); ok {
			for x, v := range gs.Pix[gs.PixOffset(r.Min.X, y):][:w] {
				d[x] = g.lut[v]
			}
			continue
		}
		for x := range d {
			d[x] = g.lut[color.GrayModel.Convert(s.At(r.Min.X+x, y)).(color.Gray).Y]
		}
	}
	return out, nil
}

// ---- tint ----

// Tint keeps the brightness of each pixel and gives it the colour c, as
// sharp's tint does: the image is made grey (the brightness of its linear
// light, as libvips' B_W), and each grey level becomes the colour with the
// L* of that grey and a* and b* those of c, weighted 1 - 4(L-0.5)^2 (L*
// from 0 to 1) so that black and white stay. Transparency is kept.
func Tint(src pipeline.Source, c color.Color) pipeline.Source {
	t := labTables()
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	_, ta, tb := t.toLab(n.R, n.G, n.B)
	var lut [256]uint32
	for v := range lut {
		L, _, _ := t.toLab(uint8(v), uint8(v), uint8(v))
		l := float64(L) / 100
		w := float32(1 - float64(4*(l-0.5)*(l-0.5)))
		r, g, b := t.fromLab(L, w*ta, w*tb)
		lut[v] = uint32(r) | uint32(g)<<8 | uint32(b)<<16
	}
	return throughGrey(src, &lut)
}

// GreyRow sets dst[i] to libvips' 8-bit B_W (sharp's greyscale) of the
// colour of pixel i of the NRGBA pixels pix, to the byte (see grey).
func GreyRow(dst, pix []uint8) {
	labTables().greyRow(dst, pix)
}

// greyRow is grey of the pixels of pix.
func (t *labTable) greyRow(dst, pix []uint8) {
	n := 0
	if useLabSIMD {
		if n = len(dst) &^ 7; n > 0 {
			greySIMD(&dst[0], &pix[:4*n][0], n, t)
		}
	}
	for i := n; i < len(dst); i++ {
		p := pix[4*i : 4*i+3 : 4*i+3]
		dst[i] = t.grey(p[0], p[1], p[2])
	}
}

// throughGrey gives every pixel of src the colour lut has for its grey,
// red lowest; transparency is kept.
func throughGrey(src pipeline.Source, lut *[256]uint32) pipeline.Source {
	t := labTables()
	return pixelParts(src, func(_ int, px []uint8) {
		var grey [256]uint8
		for len(px) > 0 {
			n := min(len(px), 4*len(grey))
			t.greyRow(grey[:n/4], px)
			for i, v := range grey[:n/4] {
				p := px[4*i : 4*i+4 : 4*i+4]
				binary.LittleEndian.PutUint32(p, lut[v]|uint32(p[3])<<24)
			}
			px = px[n:]
		}
	})
}

// grey is libvips' 8-bit B_W of an sRGB colour, to the byte (checked
// on all 2^24 colours against sharp 0.35's greyscale): the luminance of
// its linear light (Rec. 709 weights, in single precision as libvips 8.18
// works it out, red and green added first), made a level by interpolating
// between the levels of the steps of 1/255 and rounding half to even
// (adding 2^23 in single precision rounds so). Every product is rounded
// before it is added (see toLab).
func (t *labTable) grey(r, g, b uint8) uint8 {
	y := float32(t.wr[r]+t.wg[g]) + t.wb[b]
	y = min(max(y, 0), 1)
	yf := float32(y * 255)
	yi := min(int(yf), 254)
	v := float32(float32(t.bw[yi+1]-t.bw[yi]) * (yf - float32(yi)))
	return uint8(int32(float32(float32(float32(t.bw[yi])+v)+0x1p23)) - 0x1p23)
}

// ---- normalize ----

// Normalize stretches the lightness of src to the full range, as sharp's
// normalise does: in the L*a*b* colour space, the L* below which lower
// percent of the pixels lie becomes black and the L* above which 100-upper
// percent lie white, a* and b* left as they are; the lightness levels are
// whole numbers 0 to 100 as libvips counts them. An image whose lightness
// spans a level or less is left as it is. The whole image is read first,
// to count, and kept in working storage (a temporary file beyond its share
// of the limit) unless it can be read a second time (pipeline.ReadTwice).
func Normalize(src pipeline.Source, lower, upper float64) (pipeline.Source, error) {
	if !(lower >= 0 && lower < upper && upper <= 100) {
		return nil, errors.New("goimgtools: Normalize wants 0 <= lower < upper <= 100")
	}
	t := labTables()
	scan := &lightness{t: t}
	counted := pipeline.Map(src, func(strip *image.NRGBA) error {
		scan.count(strip.Pix)
		return nil
	})
	rec, replay, err := pipeline.ReadTwice(counted, src)
	if err != nil {
		return nil, err
	}
	lo, hi := scan.min, scan.max
	if lower > 0 {
		lo = scan.percent(lower)
	}
	if upper < 100 {
		hi = scan.percent(upper)
	}
	if scan.n == 0 {
		lo, hi = 0, 0
	}
	out := pipeline.Source(replay)
	if hi-lo > 1 {
		f := float32(100.0 / float64(hi-lo))
		a := -float32(lo) * f
		out = labTurn(replay, true, &[4]float32{f, a, 1, 0})
	}
	return &recorded{Source: out, rec: rec, src: counted}, nil
}

// lightness counts the L* of pixels as whole levels (libvips' histogram of
// the float band), with the smallest and largest.
type lightness struct {
	t        *labTable
	hist     [101]int64
	n        int64
	min, max int
}

func (s *lightness) count(pix []uint8) {
	var levels [256]uint8
	for ; len(pix) >= 4; pix = pix[4*min(len(pix)/4, len(levels)):] {
		n, done := min(len(pix)/4, len(levels)), 0
		if useLabSIMD {
			if done = n &^ 7; done > 0 {
				lightnessSIMD(&levels[0], &pix[0], done, s.t)
			}
		}
		var last uint32
		for i := done; i < n; i++ {
			p := pix[4*i : 4*i+4 : 4*i+4]
			if c := uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16; i > done && c == last {
				levels[i] = levels[i-1]
			} else {
				levels[i], last = uint8(max(0, min(100, int(s.t.lightness(p[0], p[1], p[2]))))), c
			}
		}
		if s.n == 0 {
			s.min, s.max = int(levels[0]), int(levels[0])
		}
		for _, l := range levels[:n] {
			s.hist[l]++
			s.min, s.max = min(s.min, int(l)), max(s.max, int(l))
		}
		s.n += int64(n)
	}
}

// percent is libvips' vips_percent on the lightness: its histogram has a
// bin for each level from 0 to the largest (x of them), the running counts
// are scaled to x-1 and cut to whole numbers (vips_hist_norm), and the
// result is the first level whose count is above pct percent of x, or x
// when none is (so 99 can give one level more than the largest). (Checked
// against vips percent at 13 percentages on three images.)
func (s *lightness) percent(pct float64) int {
	x := s.max + 1
	want := pct * float64(x) / 100
	var cum int64
	for v := 0; v < x; v++ {
		cum += s.hist[v]
		if float64(cum*int64(x-1)/s.n) > want {
			return v
		}
	}
	return x
}

// recorded is a replay of a recording, which it closes with the source the
// recording was made from.
type recorded struct {
	pipeline.Source
	rec interface{ Close() } // a pipeline.Recording, or the pipeline.Twice of ReadTwice
	src pipeline.Source
}

func (r *recorded) Opaque() bool { return pipeline.IsOpaque(r.Source) }

func (r *recorded) Close() error {
	err := r.Source.Close()
	r.rec.Close()
	if e := r.src.Close(); err == nil {
		err = e
	}
	return err
}
