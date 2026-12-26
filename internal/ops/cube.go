package ops

import (
	"errors"
	"image"

	"github.com/whhhh1500/goimgtools/pipeline"
)

const (
	// The arithmetic of Pillow's ColorLUT.c: the table's values are in
	// 1/64 of a level; a position between two points is in 1/32768.
	CubePrecision = 6
	cubeScaleBits = 18
	cubeShiftBits = 15

	// CubeSpare is how many values past its colours a table must have room
	// for: they are read, never used.
	CubeSpare = 2
)

// cubeStep is where a level of a channel is along its axis of the cube: the
// place in the table (in bytes) of the point below it, and how far it is on
// to the next one, s in 1/32768, as the pair of 16-bit weights -s and s (the
// low half first).
type cubeStep struct{ at, weights uint32 }

// Cube gives every pixel the colour the cube of size points a side has for
// its colour, interpolated between the eight points around it, to the byte
// as Pillow's Color3DLUT; table holds the size^3 colours, red changing
// fastest, and room for CubeSpare values more. Transparency is kept.
func Cube(src pipeline.Source, size int, table []int16) (pipeline.Source, error) {
	n := 3 * size * size * size
	if size < 2 || size > 65 || len(table) != n || cap(table) < n+CubeSpare {
		return nil, errors.New("goimgtools: not a colour cube")
	}
	table = table[:n+CubeSpare]
	// How far along the cube a level is, in 1/2^18 of a step: not rounded,
	// so that level 255 stays below the last point (as Pillow has it).
	scale := uint32(float64(size-1) / 255.0 * (1 << cubeScaleBits))
	row, plane := 3*size, 3*size*size
	var steps [3][256]cubeStep
	for c, step := range [3]int{3, row, plane} {
		for v := range steps[c] {
			i := uint32(v) * scale
			s := i & (1<<cubeScaleBits - 1) >> (cubeScaleBits - cubeShiftBits)
			steps[c][v] = cubeStep{at: uint32(2 * step * int(i>>cubeScaleBits)), weights: -s&0xffff | s<<16}
		}
	}
	return pipeline.Map(src, func(s *image.NRGBA) error {
		b := s.Rect
		for y := b.Min.Y; y < b.Max.Y; y++ {
			px := s.Pix[s.PixOffset(b.Min.X, y):][:4*b.Dx()]
			if useWindowSIMD && len(px) > 0 {
				cubeSIMD(&px[0], b.Dx(), &table[0], &steps, 2*row, 2*plane)
				continue
			}
			cubeRow(px, table, &steps, row, plane)
		}
		return nil
	}), nil
}

// cubeRow is Cube for a row of pixels.
func cubeRow(px []uint8, table []int16, steps *[3][256]cubeStep, row, plane int) {
	// s of the way from a to b, rounded down.
	mix := func(a, b, s int32) int32 { return a + (b-a)*s>>cubeShiftBits }
	var last uint32
	for i := 0; i+3 < len(px); i += 4 {
		p := px[i : i+4 : i+4]
		// A pixel of the colour before it is what that became.
		in := uint32(p[0]) | uint32(p[1])<<8 | uint32(p[2])<<16
		if i > 0 && in == last {
			p[0], p[1], p[2] = px[i-4], px[i-3], px[i-2]
			continue
		}
		last = in
		r, g, b := &steps[0][p[0]], &steps[1][p[1]], &steps[2][p[2]]
		s1, s2, s3 := int32(r.weights>>16), int32(g.weights>>16), int32(b.weights>>16)
		at := int(r.at+g.at+b.at) / 2
		t0, t1 := table[at:at+row+6], table[at+plane:at+plane+row+6]
		for c := range 3 {
			left := mix(mix(int32(t0[c]), int32(t0[c+3]), s1), mix(int32(t0[row+c]), int32(t0[row+c+3]), s1), s2)
			right := mix(mix(int32(t1[c]), int32(t1[c+3]), s1), mix(int32(t1[row+c]), int32(t1[row+c+3]), s1), s2)
			v := (mix(left, right, s3) + 1<<(CubePrecision-1)) >> CubePrecision
			p[c] = uint8(max(0, min(v, 255)))
		}
	}
}
