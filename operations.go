package goimgtools

import (
	"errors"
	"fmt"
	"image/color"
	"math"

	"golang.org/x/image/draw"

	"github.com/whhhh1500/goimgtools/internal/ops"
	"github.com/whhhh1500/goimgtools/internal/resize"
)

// The operations of a chain, as the caller asks for them: their options
// and the methods that add them. How they are carried out is in chain.go.

// Fit says how Resize fits the image into the requested width × height.
type Fit int

const (
	// FitInside keeps the proportions and makes the image as large as
	// possible while fitting inside the box. This is the default: nothing
	// is cut off and nothing is distorted.
	FitInside Fit = iota
	// FitCover keeps the proportions, fills the whole box and crops what
	// sticks out: by default around the centre (the default of sharp; see
	// ResizeOptions.Position and Interesting).
	FitCover
	// FitOutside keeps the proportions and makes the image as small as
	// possible while covering the box.
	FitOutside
	// FitFill stretches to exactly width × height, ignoring proportions.
	FitFill
	// FitContain keeps the proportions, fits the image inside the box like
	// FitInside, and fills the rest of the box with ResizeOptions.Background
	// so the result is exactly width × height.
	FitContain
)

// Kernel is the filter Resize interpolates with.
type Kernel int

const (
	// KernelCubic is Catmull-Rom, the default: sharp, with little ringing.
	KernelCubic Kernel = iota
	// KernelNearest takes the nearest pixel when enlarging and a plain
	// average when shrinking. Fastest, blocky.
	KernelNearest
	// KernelLinear is bilinear interpolation: fast and soft.
	KernelLinear
	// KernelMitchell is the Mitchell-Netravali cubic: a little softer than
	// KernelCubic, with less ringing.
	KernelMitchell
	// KernelLanczos2 and KernelLanczos3 are windowed sinc filters;
	// KernelLanczos3 is the sharpest and the slowest.
	KernelLanczos2
	KernelLanczos3
	// KernelMKS2013 and KernelMKS2021 are John Costella's Magic Kernel
	// Sharp of 2013 and 2021, as sharp's mks2013 and mks2021: little
	// aliasing when shrinking, with a slight sharpening built in.
	// KernelMKS2021 keeps finer detail and is the slower.
	KernelMKS2013
	KernelMKS2021
	// KernelBox is Pillow's BOX: the plain average of the covered pixels
	// when shrinking, the nearest pixel when enlarging.
	KernelBox
	// KernelHamming is Pillow's HAMMING: a sinc in a Hamming window, a
	// little sharper than KernelLinear and as fast.
	KernelHamming
)

// Method is whose arithmetic an operation follows where this package has
// more than one: its own default, or that of libvips (and so sharp) or of
// Pillow, to the byte. Resize, Blur, Sharpen, Rotate and Convolve take one;
// each says which it has and what its default is.
type Method int

const (
	// MethodDefault is the operation's own default.
	MethodDefault Method = iota
	// MethodLibvips is libvips' arithmetic, and so sharp's.
	MethodLibvips
	// MethodPillow is Pillow's arithmetic.
	MethodPillow
)

// ResizeOptions are the optional settings of Resize.
type ResizeOptions struct {
	// Fit is how the image is fitted to the width and height asked for
	// (see Fit); the default is FitInside.
	Fit Fit
	// WithoutEnlargement leaves the image at its size when the requested
	// size would make it larger.
	WithoutEnlargement bool
	// FastShrinkOnLoad lets a JPEG that is being reduced to half its size
	// or less be shrunk by 2, 4 or 8 while it is decoded (each 8×8 block
	// decoded straight to the averages of its pixels), and a lossy WebP
	// without alpha reduced to a third or less be decoded at twice the size
	// of the result (as libwebp scales while decoding), and a pyramid TIFF
	// be read from its smallest level at least the size of the result (with
	// the default method, not in linear light), leaving less for the
	// resize itself. It is markedly faster and uses less memory; the pixels
	// differ slightly from a resize of the full image, the size of the
	// result does not. With MethodLibvips it is sharp's fastShrinkOnLoad,
	// sizes included, every WebP scaled as sharp has libwebp scale it. It
	// applies when Resize is the first operation on a JPEG, WebP or TIFF,
	// and is ignored otherwise.
	//
	// Without it the default method still has the decoder reduce the image
	// when that leaves the resize a reduction of at least 2 each way, as
	// sharp does by default: a JPEG reduced to a quarter of its size or
	// less is shrunk by 2, 4 or 8, a lossy WebP without alpha reduced to a
	// quarter or less is decoded at twice the size of the result, and of a
	// pyramid TIFF the smallest level of at least twice the size of the
	// result is read (see FullDecode).
	FastShrinkOnLoad bool
	// FullDecode has the default method decode every pixel of the image
	// and weigh them all for the result, also where the decoder could have
	// reduced it first (see FastShrinkOnLoad): the arithmetic of
	// golang.org/x/image/draw's Scale on the whole image, to the byte, at
	// two to three times the time for a thumbnail of a large JPEG. It is
	// what KernelNearest and LinearLight get without asking. With
	// FastShrinkOnLoad, which asks for the opposite, it does nothing.
	FullDecode bool
	// Background fills the bars FitContain adds. The default is black.
	Background color.Color
	// Kernel is the interpolation filter; the default is KernelCubic.
	Kernel Kernel
	// CustomKernel, when set, is an interpolation filter of your own, used
	// instead of Kernel.
	CustomKernel *CustomKernel
	// Position is the part of the image FitCover keeps, and where FitContain
	// puts the image in its box: the centre by default (DefaultPosition),
	// or one of the nine positions, NorthWest to SouthEast (as sharp's
	// position).
	Position Position
	// Interesting, for FitCover, chooses the part of the image to keep by
	// what it shows, instead of Position: InterestingEntropy keeps the part
	// with the most detail, InterestingAttention the part that draws the
	// eye, as sharp's strategy.entropy and strategy.attention (libvips'
	// smartcrop) do. The resized image is held in memory while the part is
	// chosen.
	Interesting Interesting
	// LinearLight resizes in linear light, as libvips' thumbnail does with
	// linear: the levels are made linear (undoing the sRGB curve) before
	// they are averaged and encoded again after, so that fine light detail
	// (thin lines, text, a starry sky) keeps its brightness when an image
	// is reduced instead of darkening, and colours mix as light does. It
	// takes a little longer (a 24-megapixel PNG reduced to 1500 x 1000:
	// 0.74s instead of 0.64s). With FastShrinkOnLoad, the reduction the
	// decoder makes comes first, on the encoded levels. It is not
	// available with MethodLibvips.
	LinearLight bool
	// Method is the way the pixels are worked out.
	//
	// MethodDefault weights the source for each pixel at its own place, in
	// double precision, across and down at once: the arithmetic of
	// golang.org/x/image/draw's Scale, to the byte.
	//
	// MethodLibvips is sharp's resize, to the byte: libvips' vips_resize
	// on the colours multiplied by alpha in 8 bits, as sharp runs it. Down
	// the columns and then across the rows, each direction that shrinks is
	// rounded to 8 bits on its own, a reduction by more than 2 first
	// averaged in boxes of whole pixels, the kernel weighed at 1/64 of a
	// pixel in 12-bit fixed point; a direction that grows is interpolated
	// (nearest for KernelNearest, bilinear for KernelLinear, bicubic for
	// the others and for a CustomKernel). sharp's default kernel is
	// KernelLanczos3. As sharp, turns written before the Resize (Rotate,
	// Flip, Flop) are done before it, and AutoOrient after it.
	//
	// MethodPillow is Pillow's Image.resize, to the byte, its fits those
	// of ImageOps (FitInside contain, FitOutside cover, FitContain pad,
	// FitCover fit) and with ReducingGap Image.thumbnail's: across and
	// then down, each output pixel weighing the source within the kernel's
	// reach (scaled when reducing) in double precision, the weights in
	// 22-bit fixed point, each pass rounded to 8 bits; an image with
	// transparency resized with its colours multiplied by alpha (Pillow's
	// RGBa). KernelCubic (the default) is Pillow's BICUBIC, KernelLanczos3
	// LANCZOS, KernelLinear BILINEAR, KernelBox BOX, KernelHamming HAMMING
	// and KernelNearest NEAREST. Turns are done before it. With
	// FastShrinkOnLoad a JPEG is decoded reduced as Pillow's draft does for
	// the size asked (libjpeg's scaled decoding, by the largest of 8, 4
	// and 2 that fits), as im.draft(mode, size) before im.resize(size).
	Method Method
	// ReducingGap, with MethodPillow, is Pillow's reducing_gap: an image
	// (without transparency, as in Pillow) reduced by more than that many
	// times is first reduced by whole factors, averaging boxes of pixels
	// (Image.reduce), leaving at least that much to the resize, which is
	// faster and from 2 on about as good; with FastShrinkOnLoad a JPEG is
	// then decoded reduced for the box times the gap, as Image.thumbnail
	// does, which uses 2. 0, the default, is none; otherwise at least 1.
	ReducingGap float64
}

// Interesting is how FitCover chooses the part of the image it keeps.
type Interesting int

const (
	// InterestingNone keeps the part ResizeOptions.Position says.
	InterestingNone Interesting = iota
	// InterestingEntropy takes slices off the sides in steps, each time the
	// one of two opposite slices that holds less detail (whose levels have
	// the lower entropy).
	InterestingEntropy
	// InterestingAttention keeps the part that draws the eye: edges, skin
	// tones and saturated reds count, scored on the image shrunk to 32 x 32
	// and blurred over about a tenth of the crop.
	InterestingAttention
)

// CustomKernel is a resampling filter for Resize that this package does
// not have (ResizeOptions.CustomKernel): the weight a source pixel is given
// by its distance from the place a result pixel is computed for.
type CustomKernel struct {
	// Support is the distance, in source pixels at the scale of the
	// result, beyond which the weight is zero: 1 for a linear filter, 2
	// for the cubic ones, 3 for Lanczos3. A larger support is slower.
	Support float64
	// At returns the weight at distance t, 0 <= t <= Support. The weights
	// are normalised, so only their proportions matter.
	At func(t float64) float64
}

// Position names a point of a rectangle: a corner, the middle of an edge or
// the centre. One set of names serves the three places CompositeOptions
// needs a point: where on the image (Gravity), which point of the overlay
// is put there (Anchor), and which point the overlay turns around (Pivot).
type Position int

const (
	// DefaultPosition is the zero value. What it stands for is said at
	// each field: the top-left corner for Gravity, the point named like
	// Gravity for Anchor, the anchor for Pivot.
	DefaultPosition Position = iota
	NorthWest                // top-left
	North
	NorthEast
	West
	Center
	East
	SouthWest
	South
	SouthEast // bottom-right
	// CustomPosition is the point given in pixels beside the field
	// (AnchorX and AnchorY, PivotX and PivotY). It is not for Gravity,
	// where Left and Top already move the position by pixels.
	CustomPosition
)

// grid returns the column and row (0, 1 or 2) of one of the nine named
// positions.
func (p Position) grid() (col, row int, ok bool) {
	if p < NorthWest || p > SouthEast {
		return 0, 0, false
	}
	i := int(p - NorthWest)
	return i % 3, i / 3, true
}

// gridOr is grid, or (col, row) for DefaultPosition.
func (p Position) gridOr(col, row int) (int, int) {
	if c, r, ok := p.grid(); ok {
		return c, r
	}
	return col, row
}

// CompositeOptions place the overlay. The overlay is anchored at Gravity,
// then moved Left pixels right and Top pixels down (negative values move it
// left / up, e.g. a margin from the bottom-right corner).
//
// The overlay is placed in three steps. A position on the image is chosen:
// the Gravity point (a corner, the middle of an edge or the centre), moved
// by Left and Top pixels and by LeftRatio and TopRatio of the image's width
// and height. The overlay's Anchor point is put on that position. Then the
// overlay is turned by Angle around its Pivot point.
//
// With only Gravity, Left and Top set, the overlay's own corner (edge,
// centre) of the same name is the anchor: SouthEast with Left: -24, Top: -24
// puts the overlay in the bottom right corner, 24 pixels from both edges.
type CompositeOptions struct {
	// Gravity is the point of the image the position starts from; the
	// default is the top-left corner (NorthWest).
	Gravity   Position
	Left, Top int
	// LeftRatio and TopRatio move the position by a share of the image's
	// width and height, so the same options suit images of any size:
	// LeftRatio: 1.0/3, TopRatio: 1.0/3 is the point a third of the way
	// across and down from the Gravity point.
	LeftRatio, TopRatio float64
	// Anchor is the point of the overlay that is put on the position. The
	// default is the overlay's point named like Gravity. With
	// CustomPosition it is (AnchorX, AnchorY), in pixels from the overlay's
	// top-left corner.
	Anchor           Position
	AnchorX, AnchorY float64
	// Angle turns the overlay clockwise, in degrees (any value). It turns
	// around Pivot, which stays where it is: by default the anchor, else
	// another point of the overlay, or with CustomPosition (PivotX,
	// PivotY) in pixels from the overlay's top-left corner.
	Angle          float64
	Pivot          Position
	PivotX, PivotY float64
	// Opacity makes the whole overlay more transparent: 0.3 leaves 30% of
	// it. Zero means 1, fully as it is. It multiplies whatever transparency
	// the overlay has itself.
	Opacity float64
	// Tile repeats the overlay over the whole image. One copy is where the
	// options above put it; the others follow at the overlay's width plus
	// TileGapX across and its height plus TileGapY down. With Angle, every
	// copy is turned and the copies stay in straight rows and columns
	// (spaced by the turned overlay's width and height).
	Tile               bool
	TileGapX, TileGapY int
	// WidthRatio scales the overlay, before anything else, to this share
	// of the image's width, keeping its proportions: 0.2 makes it a fifth
	// as wide as the image, whatever size the image is, which keeps a
	// watermark the same to the eye over images of different sizes.
	// HeightRatio does the same by height; with both, the overlay fits
	// inside both. Zero leaves the overlay its own size; otherwise above 0
	// and at most 10. (The overlay is resized with Resize's default kernel,
	// enlarged if need be.)
	WidthRatio, HeightRatio float64
	// Blend is how the overlay's colours mix with those under it: BlendOver
	// (the default) puts them over; the others are the blend modes of CSS,
	// PDF and sharp (see BlendMode).
	Blend BlendMode
}

// BlendMode is how an overlay's colours mix with the image's under them,
// where both are there: as CSS's mix-blend-mode and PDF define them (and
// libvips' composite, so sharp's blend). The mix is then put over the
// image as BlendOver puts the overlay, with its transparency.
//
// The Porter-Duff operators (BlendClear to BlendXor) and BlendAdd and
// BlendSaturate combine the two by their transparency instead, as libvips
// computes them (sharp's blend of the same names). BlendClear, BlendSource,
// BlendIn, BlendOut, BlendDestIn and BlendDestAtop also clear the image
// where the overlay is not: BlendDestIn with a mask the size of the image
// keeps the image where the mask is opaque (rounded corners, a shape).
type BlendMode int

// The blend modes.
const (
	BlendOver       BlendMode = iota // the overlay's colour (normal)
	BlendMultiply                    // the product: darker, white leaves it be
	BlendScreen                      // the inverse of the product of inverses: lighter
	BlendOverlay                     // multiply or screen by the image's colour: more contrast
	BlendDarken                      // the darker of the two, channel by channel
	BlendLighten                     // the lighter of the two
	BlendColorDodge                  // the image brightened to reflect the overlay
	BlendColorBurn                   // the image darkened to reflect the overlay
	BlendHardLight                   // multiply or screen by the overlay's colour
	BlendSoftLight                   // a softer hard light
	BlendDifference                  // the difference, larger less smaller
	BlendExclusion                   // like difference, of lower contrast
	BlendClear                       // nothing: all transparent
	BlendSource                      // the overlay alone
	BlendIn                          // the overlay where the image is
	BlendOut                         // the overlay where the image is not
	BlendAtop                        // the overlay over the image, only where the image is
	BlendDest                        // the image alone
	BlendDestOver                    // the image over the overlay
	BlendDestIn                      // the image where the overlay is: a mask
	BlendDestOut                     // the image where the overlay is not: a cut-out
	BlendDestAtop                    // the image over the overlay, only where the overlay is
	BlendXor                         // each where the other is not
	BlendAdd                         // the sum of the two
	BlendSaturate                    // the overlay added as far as the image leaves room
)

var blendNames = [...]string{"over", "multiply", "screen", "overlay", "darken", "lighten",
	"color-dodge", "color-burn", "hard-light", "soft-light", "difference", "exclusion",
	"clear", "source", "in", "out", "atop", "dest", "dest-over", "dest-in", "dest-out", "dest-atop",
	"xor", "add", "saturate"}

// String returns the CSS (or sharp) name of the mode ("multiply",
// "color-dodge", "dest-in"), or "BlendMode(n)" for no mode.
func (b BlendMode) String() string {
	if b >= 0 && int(b) < len(blendNames) {
		return blendNames[b]
	}
	return fmt.Sprintf("BlendMode(%d)", int(b))
}

// point resolves p to pixels from the top-left corner of a w × h overlay.
// def is what DefaultPosition stands for; x and y what CustomPosition does.
func (p Position) point(w, h, defX, defY, x, y float64) (float64, float64, bool) {
	switch p {
	case DefaultPosition:
		return defX, defY, true
	case CustomPosition:
		return x, y, true
	}
	col, row, ok := p.grid()
	return w * float64(col) / 2, h * float64(row) / 2, ok
}

// Resize scales the image to width × height. A zero width or height is
// computed from the other to keep the proportions.
func (m *Image) Resize(width, height int, opts ...ResizeOptions) *Image {
	m.atMostOne("Resize", len(opts))
	var o ResizeOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if width < 0 || height < 0 || (width == 0 && height == 0) {
		return m.fail(errors.New("goimgtools: Resize needs a positive width or height"))
	}
	if o.Interesting < InterestingNone || o.Interesting > InterestingAttention {
		return m.fail(errors.New("goimgtools: unknown ResizeOptions.Interesting"))
	}
	if _, _, ok := o.Position.grid(); !ok && o.Position != DefaultPosition {
		return m.fail(errors.New("goimgtools: ResizeOptions.Position is one of the nine positions NorthWest to SouthEast"))
	}
	if o.Fit < FitInside || o.Fit > FitContain {
		return m.fail(errors.New("goimgtools: unknown resize Fit"))
	}
	kernel, err := resizeKernel(o)
	if err != nil {
		return m.fail(err)
	}
	if o.ReducingGap != 0 && (o.Method != MethodPillow || !(o.ReducingGap >= 1) || math.IsInf(o.ReducingGap, 0)) {
		return m.fail(errors.New("goimgtools: ReducingGap is at least 1, with MethodPillow"))
	}
	z := resizeOp{spec: resizeSpec{width, height, o}, kernel: kernel}
	switch o.Method {
	case MethodDefault:
	case MethodLibvips:
		if o.LinearLight {
			return m.fail(errors.New("goimgtools: LinearLight is not available with MethodLibvips"))
		}
		z.vips = vipsKernel(o)
	case MethodPillow:
		if o.LinearLight {
			return m.fail(errors.New("goimgtools: LinearLight is not available with MethodPillow"))
		}
		z.pillow = pillowFilter(o, kernel)
	default:
		return m.fail(errors.New("goimgtools: unknown ResizeOptions.Method"))
	}
	return m.add(z)
}

// pillowFilter is the filter of MethodPillow: Pillow's own, or kernel (the
// draw kernel of o) at any distance.
func pillowFilter(o ResizeOptions, kernel *draw.Kernel) resize.PillowFilter {
	if o.CustomKernel == nil {
		switch o.Kernel {
		case KernelNearest:
			return resize.PillowNearest
		case KernelBox:
			return resize.PillowBox
		case KernelLinear:
			return resize.PillowBilinear
		case KernelHamming:
			return resize.PillowHamming
		case KernelCubic:
			return resize.PillowBicubic
		case KernelLanczos3:
			return resize.PillowLanczos
		}
	}
	return resize.PillowFilter{At: resize.Within(kernel.At, kernel.Support), Support: kernel.Support}
}

// vipsKernel is the kernel of MethodLibvips (resizeKernel has checked it).
func vipsKernel(o ResizeOptions) resize.VipsKernel {
	if f := o.CustomKernel; f != nil {
		return resize.VipsKernel{Kind: resize.VipsCustom, At: f.At, Support: f.Support}
	}
	switch o.Kernel {
	case KernelBox:
		return resize.VipsKernel{Kind: resize.VipsCustom, At: resize.Box.At, Support: 0.5}
	case KernelHamming:
		return resize.VipsKernel{Kind: resize.VipsCustom, At: resize.Hamming.At, Support: 1}
	}
	return resize.VipsKernel{Kind: map[Kernel]int{
		KernelCubic: resize.VipsCubic, KernelNearest: resize.VipsNearest, KernelLinear: resize.VipsLinear,
		KernelMitchell: resize.VipsMitchell, KernelLanczos2: resize.VipsLanczos2, KernelLanczos3: resize.VipsLanczos3,
		KernelMKS2013: resize.VipsMKS2013, KernelMKS2021: resize.VipsMKS2021,
	}[o.Kernel]}
}

func resizeKernel(o ResizeOptions) (*draw.Kernel, error) {
	if f := o.CustomKernel; f != nil {
		if f.At == nil || !(f.Support > 0) || math.IsInf(f.Support, 0) {
			return nil, errors.New("goimgtools: a resize Filter needs an At function and a positive Support")
		}
		return &draw.Kernel{Support: f.Support, At: f.At}, nil
	}
	switch o.Kernel {
	case KernelCubic:
		return draw.CatmullRom, nil
	case KernelNearest:
		return resize.Nearest, nil
	case KernelLinear:
		return draw.BiLinear, nil
	case KernelMitchell:
		return resize.Mitchell, nil
	case KernelLanczos2:
		return resize.Lanczos2, nil
	case KernelLanczos3:
		return resize.Lanczos3, nil
	case KernelMKS2013:
		return resize.MKS2013, nil
	case KernelMKS2021:
		return resize.MKS2021, nil
	case KernelBox:
		return resize.Box, nil
	case KernelHamming:
		return resize.Hamming, nil
	}
	return nil, errors.New("goimgtools: unknown resize kernel")
}

// AutoOrient turns the image upright according to the EXIF orientation the
// camera recorded (and does nothing when there is none); the orientation
// written with the image is then the upright one. Anything but a plain
// left-right mirror needs the last rows of the image first, so the pixels
// are kept in working storage (a temporary file when they do not fit in
// the memory limit). When a Resize follows directly, the image is resized
// first and turned afterwards, with the same result.
func (m *Image) AutoOrient() *Image {
	m.autoOrient = true
	return m.add(turnOp{auto: true})
}

// Flip mirrors the image top to bottom.
func (m *Image) Flip() *Image { return m.add(turnOp{o: ops.Flip}) }

// Flop mirrors the image left to right.
func (m *Image) Flop() *Image { return m.add(turnOp{o: ops.Flop}) }

// Crop keeps the given region (in pixels of the image at this point in the
// chain).
func (m *Image) Crop(left, top, width, height int) *Image {
	return m.add(extractOp{left, top, width, height})
}

// Flatten removes transparency by placing the image on a background colour,
// as sharp's flatten does (libvips' flatten, to the byte): each colour
// (colour*alpha + background*(255-alpha)) / 255, the fraction dropped.
func (m *Image) Flatten(background color.Color) *Image {
	if background == nil {
		return m.fail(errors.New("goimgtools: Flatten needs a background colour"))
	}
	return m.add(flattenOp{background})
}

// Composite draws overlay (for example a watermark) on top of the image.
// The overlay may have its own chain, e.g. Open("logo.png").Resize(200, 0).
// It is read along with the image, a few rows at a time, so it may be of
// any size; turned (Angle) it is held once, as it comes, and repeated
// (Tile) once as it is drawn, counted towards the memory limit. An overlay
// whose chain is a Resize alone that enlarges it (the default Method and
// Kernel, FitInside, FitOutside or FitFill, without LinearLight or
// FastShrinkOnLoad) is turned from its pixels as read, enlarged in the same
// resampling: held at the size it was read, not the larger one.
func (m *Image) Composite(overlay *Image, opts ...CompositeOptions) *Image {
	m.atMostOne("Composite", len(opts))
	if overlay == nil {
		return m.fail(errors.New("goimgtools: Composite needs an overlay image"))
	}
	if overlay == m {
		return m.fail(errors.New("goimgtools: an image cannot be composited onto itself"))
	}
	var o CompositeOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	return m.add(compositeOp{overlay, o})
}
