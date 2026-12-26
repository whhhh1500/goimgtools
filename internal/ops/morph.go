package ops

import (
	"errors"

	"github.com/whhhh1500/goimgtools/internal/pixels"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// sharp's dilate and erode: libvips' morph with a square mask of zeros,
// inverted after. For each channel that comes to the bitwise AND (dilate)
// or OR (erode) of the square of 2·width+1 pixels around a pixel, the
// square reaching past the edges onto copies of the edge pixels. Both are
// worked out here as one pass down and one across: down, the rows of the
// square combined; across, from the combinations of 2, 4, 8... pixels from
// each on, two of which make the square, so that a square twice as wide
// takes one pass more. (libvips looks at every pixel of the square.)

// MaxMorphWidth is the largest width Morph takes, as sharp.
const MaxMorphWidth = 65536

// Morph gives each channel of each pixel the bitwise AND (dilate) or OR
// (erode) of the square of 2·width+1 pixels around it, as sharp's dilate
// and erode, to the byte.
func Morph(src pipeline.Source, width int, dilate bool) (pipeline.Source, error) {
	if width < 1 || width > MaxMorphWidth {
		return nil, errors.New("goimgtools: dilate and erode width must be 1 to 65536")
	}
	b := src.Bounds()
	w := b.Dx()
	// A square wider than the image reaches the same pixels as one as wide
	// (those past the edges being copies).
	rv, rh := min(width, max(b.Dy()-1, 0)), min(width, max(w-1, 0))
	return newWindow(src, rv, func() func(win [][]uint8, dst []uint8) {
		pad := make([]uint8, 4*(w+2*rh))
		return func(win [][]uint8, dst []uint8) { morphRow(win, dst, pad, w, rh, dilate) }
	})
}

// morphRow makes a row of the result from the rows of its window, through
// pad, the row combined down with r copies of its ends beyond them.
func morphRow(win [][]uint8, dst, pad []uint8, w, r int, and bool) {
	if w == 0 {
		return
	}
	// Down: the rows of the window, each once (the copies past the edges
	// are the same rows).
	c := pad[4*r : 4*(r+w)]
	copy(c, win[0][:4*w])
	last := &win[0][0]
	for _, row := range win[1:] {
		if &row[0] != last {
			last = &row[0]
			pixels.Combine(c, c, row[:len(c)], and)
		}
	}
	for k := 0; k < r; k++ {
		copy(pad[4*k:4*k+4], c[:4])
		copy(pad[4*(r+w+k):4*(r+w+k)+4], c[4*(w-1):])
	}
	// Across: the square at x is the pixels x to x+2r of pad. Each pass
	// makes a pixel the combination of twice as many from it on, itself
	// with the one that far ahead (a pixel combined twice changes nothing),
	// until two such make the square.
	n, have := 2*r+1, 1
	for ; 2*have < n; have *= 2 {
		m := len(pad) - 4*have
		pixels.Combine(pad[:m], pad[:m], pad[4*have:], and)
	}
	pixels.Combine(dst[:4*w], pad[:4*w], pad[4*(n-have):], and)
}
