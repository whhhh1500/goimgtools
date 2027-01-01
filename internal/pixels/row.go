package pixels

import (
	"image"
	"image/color"
)

// RowNRGBA writes the w pixels of row y of s from column x0 on to dst as
// RGBA, colour not multiplied by alpha, four bytes each: what
// color.NRGBAModel makes of them, without asking for them one at a time.
func RowNRGBA(dst []uint8, s image.Image, x0, y, w int) {
	dst = dst[:4*w]
	switch p := s.(type) {
	case *image.NRGBA:
		copy(dst, p.Pix[p.PixOffset(x0, y):])
		return
	case *image.RGBA:
		sp := p.Pix[p.PixOffset(x0, y):][:4*w]
		for x := 0; x < len(dst); x += 4 {
			d, s := dst[x:x+4:x+4], sp[x:x+4:x+4]
			switch a := uint32(s[3]); a {
			case 255:
				copy(d, s)
			case 0:
				d[0], d[1], d[2], d[3] = 0, 0, 0, 0
			default:
				a16 := a * 0x101
				d[0] = uint8((uint32(s[0]) * 0x101 * 0xffff / a16) >> 8)
				d[1] = uint8((uint32(s[1]) * 0x101 * 0xffff / a16) >> 8)
				d[2] = uint8((uint32(s[2]) * 0x101 * 0xffff / a16) >> 8)
				d[3] = uint8(a)
			}
		}
		return
	case *image.Gray:
		for x, v := range p.Pix[p.PixOffset(x0, y):][:w] {
			d := dst[4*x : 4*x+4 : 4*x+4]
			d[0], d[1], d[2], d[3] = v, v, v, 255
		}
		return
	case *image.YCbCr:
		half := p.SubsampleRatio == image.YCbCrSubsampleRatio420 || p.SubsampleRatio == image.YCbCrSubsampleRatio422
		full := p.SubsampleRatio == image.YCbCrSubsampleRatio444 || p.SubsampleRatio == image.YCbCrSubsampleRatio440
		if full || half && x0%2 == 0 {
			c := p.COffset(x0, y)
			if YCbCr(dst, p.Y[p.YOffset(x0, y):][:w], p.Cb[c:], p.Cr[c:], half) {
				return
			}
		}
		yi := p.YOffset(x0, y)
		for x := 0; x < w; x++ {
			ci := p.COffset(x0+x, y)
			d := dst[4*x : 4*x+4 : 4*x+4]
			d[0], d[1], d[2] = color.YCbCrToRGB(p.Y[yi+x], p.Cb[ci], p.Cr[ci])
			d[3] = 255
		}
		return
	case *image.NYCbCrA:
		yi, ai := p.YOffset(x0, y), p.AOffset(x0, y)
		for x := 0; x < w; x++ {
			ci := p.COffset(x0+x, y)
			d := dst[4*x : 4*x+4 : 4*x+4]
			switch a := uint32(p.A[ai+x]); a {
			case 255:
				d[0], d[1], d[2] = color.YCbCrToRGB(p.Y[yi+x], p.Cb[ci], p.Cr[ci])
				d[3] = 255
			case 0:
				d[0], d[1], d[2], d[3] = 0, 0, 0, 0
			default:
				// Multiplied by alpha (color.NYCbCrA.RGBA) and divided by it
				// again, as the model does.
				r, g, b := ycbcr16(p.Y[yi+x], p.Cb[ci], p.Cr[ci])
				a16 := a * 0x101
				d[0] = uint8((r * a16 / 0xffff * 0xffff / a16) >> 8)
				d[1] = uint8((g * a16 / 0xffff * 0xffff / a16) >> 8)
				d[2] = uint8((b * a16 / 0xffff * 0xffff / a16) >> 8)
				d[3] = uint8(a)
			}
		}
		return
	case *image.Paletted:
		// The entries the row uses are converted once each.
		var lut [256][4]uint8
		var have [4]uint64
		for x, v := range p.Pix[p.PixOffset(x0, y):][:w] {
			if have[v>>6]>>(v&63)&1 == 0 {
				have[v>>6] |= 1 << (v & 63)
				if int(v) < len(p.Palette) {
					n := color.NRGBAModel.Convert(p.Palette[v]).(color.NRGBA)
					lut[v] = [4]uint8{n.R, n.G, n.B, n.A}
				}
			}
			copy(dst[4*x:4*x+4], lut[v][:])
		}
		return
	}
	for x := 0; x < w; x++ {
		n := color.NRGBAModel.Convert(s.At(x0+x, y)).(color.NRGBA)
		d := dst[4*x : 4*x+4 : 4*x+4]
		d[0], d[1], d[2], d[3] = n.R, n.G, n.B, n.A
	}
}

// RowGrey writes the grey levels of the w pixels of row y of s from column
// x0 on to dst: of each colour laid on black, by the weights of
// image/color (299, 587 and 114 in a thousand), from its 16-bit values
// as At(x, y).RGBA() gives them.
func RowGrey(dst []uint8, s image.Image, x0, y, w int) {
	dst = dst[:w]
	grey := func(r, g, b uint32) uint8 { return uint8((19595*r + 38470*g + 7471*b + 1<<15) >> 24) }
	switch p := s.(type) {
	case *image.Gray:
		copy(dst, p.Pix[p.PixOffset(x0, y):])
		return
	case *image.RGBA:
		sp := p.Pix[p.PixOffset(x0, y):][:4*w]
		for x := range dst {
			s := sp[4*x : 4*x+4 : 4*x+4]
			dst[x] = grey(uint32(s[0])*0x101, uint32(s[1])*0x101, uint32(s[2])*0x101)
		}
		return
	case *image.NRGBA:
		sp := p.Pix[p.PixOffset(x0, y):][:4*w]
		for x := range dst {
			s := sp[4*x : 4*x+4 : 4*x+4]
			a := uint32(s[3])
			// As color.NRGBA.RGBA multiplies by alpha.
			dst[x] = grey(uint32(s[0])*0x101*a/0xff, uint32(s[1])*0x101*a/0xff, uint32(s[2])*0x101*a/0xff)
		}
		return
	case *image.YCbCr:
		yi := p.YOffset(x0, y)
		for x := range dst {
			ci := p.COffset(x0+x, y)
			dst[x] = grey(ycbcr16(p.Y[yi+x], p.Cb[ci], p.Cr[ci]))
		}
		return
	case *image.NYCbCrA:
		yi, ai := p.YOffset(x0, y), p.AOffset(x0, y)
		for x := range dst {
			ci := p.COffset(x0+x, y)
			r, g, b := ycbcr16(p.Y[yi+x], p.Cb[ci], p.Cr[ci])
			a := uint32(p.A[ai+x]) * 0x101
			dst[x] = grey(r*a/0xffff, g*a/0xffff, b*a/0xffff)
		}
		return
	}
	for x := range dst {
		r, g, b, _ := s.At(x0+x, y).RGBA()
		dst[x] = grey(r, g, b)
	}
}

// ycbcr16 is the colour of a Y'CbCr sample in 16 bits, as color.YCbCr.RGBA
// works it out (its high bytes are color.YCbCrToRGB's).
func ycbcr16(y, cb, cr uint8) (r, g, b uint32) {
	yy1 := int32(y) * 0x10101
	cb1, cr1 := int32(cb)-128, int32(cr)-128
	cut := func(v int32) uint32 {
		if uint32(v)&0xff000000 == 0 {
			return uint32(v >> 8)
		}
		return uint32(^(v >> 31) & 0xffff)
	}
	return cut(yy1 + 91881*cr1), cut(yy1 - 22554*cb1 - 46802*cr1), cut(yy1 + 116130*cb1)
}
