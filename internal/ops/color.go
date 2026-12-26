package ops

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"sync"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// ---- grayscale ----

// Grayscale turns src into shades of grey. The grey of a pixel is the
// Rec. 601 luma of its colours rounded to the nearest level, as
// image/color's RGBToYCbCr, JPEG encoders and Pillow's convert("L")
// compute it; for a JPEG (YCbCr strips) it is the stored brightness
// itself. An opaque source gives *image.Gray strips; one that can be
// transparent gives NRGBA strips with red, green and blue equal and the
// transparency kept.
func Grayscale(src pipeline.Source) pipeline.Source {
	if !pipeline.IsOpaque(src) {
		return pipeline.Map(src, func(strip *image.NRGBA) error {
			for i := 0; i < len(strip.Pix); i += 4 {
				p := strip.Pix[i : i+4 : i+4]
				y := luma(p[0], p[1], p[2])
				p[0], p[1], p[2] = y, y, y
			}
			return nil
		})
	}
	if src.ColorModel() == color.GrayModel {
		return src
	}
	env := pipeline.EnvOf(src)
	return &grayscale{src: src, env: env}
}

// luma is the Rec. 601 brightness of 8-bit colours, in 16 fractional bits
// and rounded: at most half a level from the exact value, and the Y of
// color.RGBToYCbCr. (color.GrayModel goes through 16 bits and drops the
// low byte, up to a level off.)
func luma(r, g, b uint8) uint8 {
	return uint8((19595*uint32(r) + 38470*uint32(g) + 7471*uint32(b) + 1<<15) >> 16)
}

// lumaOf is luma for an opaque colour of any model.
func lumaOf(c color.Color) uint8 {
	r, g, b, _ := c.RGBA()
	return luma(uint8(r>>8), uint8(g>>8), uint8(b>>8))
}

type grayscale struct {
	src      pipeline.Source
	env      *pipeline.Env
	buf      []uint8
	reserved int64
	lut      [256]uint8 // the palette of a paletted source, as grey
	lutFor   color.Palette
}

func (g *grayscale) Env() *pipeline.Env      { return g.env }
func (g *grayscale) Bounds() image.Rectangle { return g.src.Bounds() }
func (g *grayscale) ColorModel() color.Model { return color.GrayModel }
func (g *grayscale) Opaque() bool            { return true }

func (g *grayscale) Close() error {
	g.env.Budget.Release(g.reserved)
	g.reserved, g.buf = 0, nil
	return g.src.Close()
}

func (g *grayscale) Next() (image.Image, error) {
	s, err := g.src.Next()
	if err != nil {
		return nil, err
	}
	r := s.Bounds()
	if gs, ok := s.(*image.Gray); ok {
		return gs, nil
	}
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
		switch p := s.(type) {
		case *image.YCbCr:
			copy(d, p.Y[p.YOffset(r.Min.X, y):][:w])
		case *image.NYCbCrA:
			copy(d, p.Y[p.YOffset(r.Min.X, y):][:w])
		case *image.Gray16:
			sp := p.Pix[p.PixOffset(r.Min.X, y):][:2*w]
			for x := range d {
				d[x] = sp[2*x]
			}
		case *image.RGBA:
			sp := p.Pix[p.PixOffset(r.Min.X, y):][:4*w]
			for x := range d {
				d[x] = luma(sp[4*x], sp[4*x+1], sp[4*x+2])
			}
		case *image.NRGBA:
			sp := p.Pix[p.PixOffset(r.Min.X, y):][:4*w]
			for x := range d {
				d[x] = luma(sp[4*x], sp[4*x+1], sp[4*x+2])
			}
		case *image.Paletted:
			if len(g.lutFor) != len(p.Palette) || len(p.Palette) > 0 && &g.lutFor[0] != &p.Palette[0] {
				g.lutFor = p.Palette
				for i, c := range p.Palette {
					if i > 255 {
						break
					}
					g.lut[i] = lumaOf(c)
				}
			}
			for x, v := range p.Pix[p.PixOffset(r.Min.X, y):][:w] {
				d[x] = g.lut[v]
			}
		default:
			for x := range d {
				d[x] = lumaOf(s.At(r.Min.X+x, y))
			}
		}
	}
	return out, nil
}

// ---- modulate ----

// Modulate changes the brightness, saturation and hue of src the way sharp
// (libvips) does: in the LCh colour space (CIE L*a*b* under D65 in polar
// form), L is multiplied by brightness, C by saturation, and hue degrees
// are added to h. Transparency is kept. 1, 1, 0 leaves the image as it is.
func Modulate(src pipeline.Source, brightness, saturation, hue, lightness float64) (pipeline.Source, error) {
	for _, v := range []float64{brightness, saturation, hue, lightness} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errors.New("goimgtools: Modulate takes finite numbers")
		}
	}
	if brightness < 0 || saturation < 0 {
		return nil, errors.New("goimgtools: Modulate brightness and saturation are factors, at least 0")
	}
	if brightness == 1 && saturation == 1 && math.Mod(hue, 360) == 0 && lightness == 0 {
		return src, nil
	}
	sin, cos := math.Sincos(hue * math.Pi / 180)
	// Hue turns (a, b) about the grey axis; saturation scales it.
	return labTurn(src, false, &[4]float32{float32(brightness), float32(lightness),
		float32(saturation * cos), float32(saturation * sin)}), nil
}

// labTurn makes L* of every pixel L* times m[0] plus m[1], and turns and
// scales a* and b* by m[2] and m[3], their cosine and sine parts.
// Transparency is kept; pixels nothing shows of (alpha 0) are left as they
// are unless clear.
func labTurn(src pipeline.Source, clear bool, m *[4]float32) pipeline.Source {
	t := labTables()
	turn := func(r, g, b8 uint8) (uint8, uint8, uint8) {
		L, a, b := t.toLab(r, g, b8)
		// Each product rounded before it is added: see toLab.
		return t.fromLab(float32(L*m[0])+m[1], float32(a*m[2])-float32(b*m[3]), float32(a*m[3])+float32(b*m[2]))
	}
	if !useLabSIMD {
		return eachColour(src, clear, turn)
	}
	skip := ^uint32(0)
	if clear {
		skip = 0
	}
	return pixelParts(src, func(_ int, px []uint8) {
		n := len(px) &^ 31
		if n > 0 {
			labTurnSIMD(&px[0], n/4, t, m, skip)
		}
		for px = px[n:]; len(px) > 0; px = px[4:] {
			if px[3] != 0 || clear {
				px[0], px[1], px[2] = turn(px[0], px[1], px[2])
			}
		}
	})
}

// pixelParts calls f for every row of the strips of src, as pixels it may
// change. With helpers, the rows of a strip are shared out, in parts of at
// least 8K pixels: part is the number of the part a row is in, from 0 to
// the number of helpers.
func pixelParts(src pipeline.Source, f func(part int, px []uint8)) pipeline.Source {
	env := pipeline.EnvOf(src)
	ways := env.Helpers() + 1
	return pipeline.Map(src, func(strip *image.NRGBA) error {
		rows := strip.Rect.Dy()
		parts := max(1, min(ways, rows, rows*strip.Rect.Dx()/(8<<10)))
		row := 4 * strip.Rect.Dx()
		env.Parallel(parts, func(k int) {
			for y := k * rows / parts; y < (k+1)*rows/parts; y++ {
				f(k, strip.Pix[y*strip.Stride:][:row])
			}
		})
		return nil
	})
}

// eachColour gives every pixel of src the colour f makes of its colour,
// transparency kept; pixels nothing shows of (alpha 0) are left as they
// are unless clear. f is slow: each part of a strip has a cache of the
// colours it has turned (a photograph has a few hundred thousand colours
// among its millions of pixels), where the result of a colour, worked out
// once, is looked up.
func eachColour(src pipeline.Source, clear bool, f func(r, g, b uint8) (uint8, uint8, uint8)) pipeline.Source {
	env := pipeline.EnvOf(src)
	ways := env.Helpers() + 1
	caches := make([][]colorEntry, ways)
	cached := env.Budget.TryReserveWork(int64(ways) * colorCacheBytes)
	// The pixels of a part of a strip.
	turn := func(pix []uint8, cache []colorEntry) {
		// The colour before, the result kept with it. (No colour is 1<<24.)
		var one [1]colorEntry
		last := &one[0]
		for i := 0; i+3 < len(pix); i += 4 {
			v := binary.LittleEndian.Uint32(pix[i:])
			if v>>24 == 0 && !clear {
				continue
			}
			key := v&0xffffff | 1<<24
			if last.key != key {
				e := &one[0]
				if cache != nil {
					e = &cache[colorSlot(key)&(1<<colorCacheBits-1)]
				}
				if e.key != key {
					r, g, b := f(uint8(v), uint8(v>>8), uint8(v>>16))
					*e = colorEntry{key, uint32(r) | uint32(g)<<8 | uint32(b)<<16}
				}
				last = e
			}
			binary.LittleEndian.PutUint32(pix[i:], v&0xff000000|last.out)
		}
	}
	m := pixelParts(src, func(k int, px []uint8) {
		if cached && caches[k] == nil {
			caches[k] = make([]colorEntry, 1<<colorCacheBits)
		}
		turn(px, caches[k])
	})
	if !cached {
		return m
	}
	return &releasing{Source: m, release: func() { env.Budget.Release(int64(ways) * colorCacheBytes) }}
}

// colorEntry is a colour (in the low 24 bits of key, red lowest, bit 24
// set) and what an operation turns it into (the same way, bit 24 clear).
type colorEntry struct{ key, out uint32 }

// The colour caches: direct-mapped, 32K entries of 8 bytes.
const (
	colorCacheBits  = 15
	colorCacheBytes = 8 << colorCacheBits
)

// colorSlot is the entry of the cache that colour key goes to.
func colorSlot(key uint32) uint32 { return key * 2654435761 >> (32 - colorCacheBits) }

// releasing is a source that gives back memory of the budget when closed.
type releasing struct {
	pipeline.Source
	release func()
}

func (r *releasing) Opaque() bool { return pipeline.IsOpaque(r.Source) }

func (r *releasing) Close() error {
	if r.release != nil {
		r.release()
		r.release = nil
	}
	return r.Source.Close()
}

// labTable holds what converting between 8-bit sRGB and L*a*b* is made
// fast with.
type labTable struct {
	linear [256]float32 // sRGB level to linear light
	// cbrt is f(t) of the L*a*b* definition on [0, 1] in cbrtSteps
	// steps, to interpolate between.
	cbrt [cbrtSteps + 2]float32
	// gamma is linear light on [0, 1] in gammaSteps steps to sRGB levels.
	gamma [gammaSteps + 1]uint8
	// bw is the sRGB level of linear light i/255, rounded: libvips'
	// table for its 8-bit B_W.
	bw [257]int32
	// wr, wg and wb are the parts of the luminance of B_W: the linear
	// light of each level times its weight, all in single precision as
	// libvips 8.18 (sharp 0.35) works them out, from its own table of
	// linear light (which differs from linear in the last bit of some).
	wr, wg, wb [256]float32
}

const (
	cbrtSteps  = 4096
	gammaSteps = 1 << 14
	// D65 white.
	whiteX, whiteZ = 0.95047, 1.08883
	labEpsilon     = 216.0 / 24389 // (6/29)^3
	labKappa       = 24389.0 / 27
)

var labOnce = sync.OnceValue(func() *labTable {
	t := &labTable{}
	for i := range t.linear {
		v := float64(i) / 255
		if v <= 0.04045 {
			v /= 12.92
		} else {
			v = math.Pow((v+0.055)/1.055, 2.4)
		}
		t.linear[i] = float32(v)
	}
	for i := range t.cbrt {
		t.cbrt[i] = float32(labF(float64(i) / cbrtSteps))
	}
	for i := range t.gamma {
		v := float64(i) / gammaSteps
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = float64(1.055*math.Pow(v, 1/2.4)) - 0.055
		}
		t.gamma[i] = uint8(math.Round(math.Max(0, math.Min(1, v)) * 255))
	}
	for i := range t.bw {
		v := float64(i) / 255
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = float64(1.055*math.Pow(v, 1/2.4)) - 0.055
		}
		t.bw[i] = int32(math.RoundToEven(255 * v))
	}
	for i := range t.wr {
		// libvips' v2Y_8: f / 12.92F, or powf((f + 0.055F) / 1.055F,
		// 2.4F), f = (float) i / 255; powf is the power in double
		// precision rounded to single.
		l := float32(i) / 255
		if l <= 0.04045 {
			l /= float32(12.92)
		} else {
			l = float32(math.Pow(float64((l+float32(0.055))/float32(1.055)), float64(float32(2.4))))
		}
		t.wr[i], t.wg[i], t.wb[i] = float32(0.2126)*l, float32(0.7152)*l, float32(0.0722)*l
	}
	return t
})

func labTables() *labTable { return labOnce() }

func labF(t float64) float64 {
	if t > labEpsilon {
		return math.Cbrt(t)
	}
	return (float64(labKappa*t) + 16) / 116
}

// f is labF, from the table where t is within it.
func (t *labTable) f(v float32) float32 {
	if v < 0 {
		v = 0
	}
	if v >= 1 {
		return float32(labF(float64(v)))
	}
	x := float32(v * cbrtSteps)
	i := int(x)
	frac := x - float32(i)
	return t.cbrt[i] + float32((t.cbrt[i+1]-t.cbrt[i])*frac)
}

func fInv(v float32) float32 {
	if v > 6.0/29 {
		return v * v * v
	}
	return (float32(116*v) - 16) / labKappa
}

// lightness is the L* toLab gives alone.
//
// toLab and fromLab round every product before adding it to something
// (the explicit float32 conversions): Go may otherwise fuse a
// multiplication and an addition into one instruction, which rounds once
// instead of twice, on some processors (ARM64, PowerPC, s390x, RISC-V)
// and not on others, and the same image would come out differently.
func (t *labTable) lightness(r8, g8, b8 uint8) float32 {
	y := float32(0.2126729*t.linear[r8]) + float32(0.7151522*t.linear[g8]) + float32(0.0721750*t.linear[b8])
	return float32(116*t.f(y)) - 16
}

func (t *labTable) toLab(r8, g8, b8 uint8) (L, a, b float32) {
	r, g, bl := t.linear[r8], t.linear[g8], t.linear[b8]
	x := (float32(0.4124564*r) + float32(0.3575761*g) + float32(0.1804375*bl)) / whiteX
	y := float32(0.2126729*r) + float32(0.7151522*g) + float32(0.0721750*bl)
	z := (float32(0.0193339*r) + float32(0.1191920*g) + float32(0.9503041*bl)) / whiteZ
	fx, fy, fz := t.f(x), t.f(y), t.f(z)
	return float32(116*fy) - 16, 500 * (fx - fy), 200 * (fy - fz)
}

func (t *labTable) fromLab(L, a, b float32) (uint8, uint8, uint8) {
	fy := (L + 16) / 116
	x := whiteX * fInv(fy+a/500)
	y := fInv(fy)
	z := whiteZ * fInv(fy-b/200)
	r := float32(3.2404542*x) - float32(1.5371385*y) - float32(0.4985314*z)
	g := float32(-0.9692660*x) + float32(1.8760108*y) + float32(0.0415560*z)
	bl := float32(0.0556434*x) - float32(0.2040259*y) + float32(1.0572252*z)
	return t.level(r), t.level(g), t.level(bl)
}

// level turns linear light into an sRGB level, clipping what is outside
// the gamut.
func (t *labTable) level(v float32) uint8 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return t.gamma[int(float32(v*gammaSteps)+0.5)]
}
