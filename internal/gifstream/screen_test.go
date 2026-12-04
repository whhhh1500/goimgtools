package gifstream

import (
	"bytes"
	"compress/lzw"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"io"
	"testing"
)

// refDecode is what Open must give: gif.Decode's first frame, read as Pillow
// reads it (the data after its last pixel skipped: trimSurplus) and put on
// the logical screen (onScreenRef).
func refDecode(data []byte) (image.Image, error) {
	m, err := gif.Decode(bytes.NewReader(data))
	if err != nil {
		clean, ok := trimSurplus(data, 1)
		if !ok {
			return nil, err
		}
		if m, err = gif.Decode(bytes.NewReader(clean)); err != nil {
			return nil, err
		}
	}
	return onScreenRef(m.(*image.Paletted), data), nil
}

// refDecodeAll is gif.DecodeAll, every frame read as Pillow reads it.
func refDecodeAll(data []byte) (*gif.GIF, error) {
	g, err := gif.DecodeAll(bytes.NewReader(data))
	if err == nil {
		return g, nil
	}
	clean, ok := trimSurplus(data, -1)
	if !ok {
		return nil, err
	}
	if g, err2 := gif.DecodeAll(bytes.NewReader(clean)); err2 == nil {
		return g, nil
	}
	return nil, err
}

// trimSurplus rewrites the image data of the first frames (of all of them
// if frames < 0) to hold just their pixels, decoded with compress/lzw: what
// follows the last pixel, codes and sub-blocks, is dropped, and a file that
// ends within a frame's data after its last pixel ends after that frame, as
// Pillow reads it. ok is false if the file cannot be walked
// that far.
func trimSurplus(data []byte, frames int) (out []byte, ok bool) {
	if len(data) < 13 {
		return nil, false
	}
	p := 13
	if data[10]&fColorTable != 0 {
		p += 3 << (1 + data[10]&fColorTableBitsMask)
	}
	if p > len(data) {
		return nil, false
	}
	out = append(out, data[:p]...)
	for n := 0; p < len(data) && (frames < 0 || n < frames); {
		switch data[p] {
		case sExtension:
			q := p + 2
			for {
				if q >= len(data) {
					return nil, false
				}
				if data[q] == 0 {
					break
				}
				q += 1 + int(data[q])
			}
			q++
			out = append(out, data[p:q]...)
			p = q
		case sImageDescriptor:
			if p+10 > len(data) {
				return nil, false
			}
			w := int(data[p+5]) | int(data[p+6])<<8
			h := int(data[p+7]) | int(data[p+8])<<8
			fields := data[p+9]
			q := p + 10
			if fields&fColorTable != 0 {
				q += 3 << (1 + fields&fColorTableBitsMask)
			}
			if q >= len(data) {
				return nil, false
			}
			lit := int(data[q])
			q++
			if lit < 2 || lit > 8 {
				return nil, false
			}
			head := q
			var z []byte
			cut := false // the file ends within the frame's data
			for {
				if q >= len(data) {
					cut = true
					break
				}
				k := int(data[q])
				q++
				if k == 0 {
					break
				}
				if q+k > len(data) {
					cut = true // a sub-block cut short is not read at all
					break
				}
				z = append(z, data[q:q+k]...)
				q += k
			}
			pix := make([]byte, w*h)
			if _, err := io.ReadFull(lzw.NewReader(bytes.NewReader(z), lzw.LSB, lit), pix); err != nil {
				return nil, false
			}
			out = append(out, data[p:head]...)
			out = append(append(out, lzwBlocks(lit, pix, 255)...), 0)
			if cut {
				return out, true
			}
			p = q
			n++
		default:
			return append(out, data[p:]...), true
		}
	}
	return append(out, data[p:]...), true
}

// onScreenRef puts a frame at its place on the logical screen of data, the
// rest transparent: paletted, in the frame's transparent colour (its last
// palette entry of alpha 0) or in one added to its palette; NRGBA if it has
// 256 colours and none of them transparent.
func onScreenRef(m *image.Paletted, data []byte) image.Image {
	screen := image.Rect(0, 0, int(data[6])|int(data[7])<<8, int(data[8])|int(data[9])<<8)
	if m.Rect == screen {
		return m
	}
	ti := -1
	for i := len(m.Palette) - 1; i >= 0; i-- {
		if _, _, _, a := m.Palette[i].RGBA(); a == 0 {
			ti = i
			break
		}
	}
	pal := m.Palette
	if ti < 0 && len(pal) < 256 {
		pal = append(append(color.Palette(nil), pal...), color.RGBA{})
		ti = len(pal) - 1
	}
	if ti < 0 {
		n := image.NewNRGBA(screen)
		draw.Draw(n, m.Rect, m, m.Rect.Min, draw.Src)
		return n
	}
	p := image.NewPaletted(screen, pal)
	for i := range p.Pix {
		p.Pix[i] = byte(ti)
	}
	for y := m.Rect.Min.Y; y < m.Rect.Max.Y; y++ {
		copy(p.Pix[p.PixOffset(m.Rect.Min.X, y):], m.Pix[m.PixOffset(m.Rect.Min.X, y):][:m.Rect.Dx()])
	}
	return p
}

// TestOnScreen: a first frame smaller than the screen is put at its place,
// the rest transparent, in its transparent colour, in one added to its
// palette, or (256 colours, none transparent) as NRGBA; the frame's pixels
// are gif.Decode's, the rest of the screen alpha 0. Real files: the 4×4
// frame at (14,0) of a 24×24 progress animation, which gif.Decode gives
// alone; a 499×478 frame on a 499×479 screen.
func TestOnScreen(t *testing.T) {
	gce := []byte{sExtension, eGraphicControl, 4, 1, 0, 0, 2, 0}
	data := func(litWidth, n, mod int) []byte {
		p := make([]byte, n)
		for i := range p {
			p[i] = byte(i * 7 % mod)
		}
		return append(lzwBlocks(litWidth, p, 255), 0)
	}
	trailer := []byte{sTrailer}
	for _, c := range []struct {
		name  string
		data  []byte
		model color.Model // nil: paletted
		ti    int
	}{
		{"offset, transparent index", handGIF(20, 10, 1, gce, 5, 3, 10, 4, 0, nil, 2, data(2, 40, 4), trailer), nil, 2},
		{"offset, no transparency", handGIF(20, 10, 1, nil, 5, 3, 10, 4, 0, nil, 2, data(2, 40, 4), trailer), nil, 4},
		{"offset interlaced", handGIF(20, 10, 1, nil, 5, 3, 10, 4, fInterlace, nil, 2, data(2, 40, 4), trailer), nil, 4},
		{"one row short", handGIF(20, 10, 1, nil, 0, 0, 20, 9, 0, nil, 2, data(2, 180, 4), trailer), nil, 4},
		{"256 colours", handGIF(20, 10, 7, nil, 14, 0, 4, 4, 0, nil, 8, data(8, 16, 256), trailer), color.NRGBAModel, -1},
		{"256 colours, transparent", handGIF(20, 10, 7, gce, 14, 0, 4, 4, 0, nil, 8, data(8, 16, 256), trailer), nil, 2},
		{"empty frame", handGIF(20, 10, 1, nil, 4, 2, 0, 5, 0, nil, 2, data(2, 0, 4), trailer), nil, 4},
	} {
		frame, err := gif.Decode(bytes.NewReader(c.data))
		if err != nil {
			t.Fatalf("%s: gif.Decode: %v", c.name, err)
		}
		src, err := Open(bytes.NewReader(c.data), nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if src.Bounds() != image.Rect(0, 0, 20, 10) {
			t.Errorf("%s: bounds %v, want the screen", c.name, src.Bounds())
		}
		if c.model != nil && src.ColorModel() != c.model {
			t.Errorf("%s: colour model %T", c.name, src.ColorModel())
		}
		if pal, ok := src.ColorModel().(color.Palette); ok && c.model == nil {
			if _, _, _, a := pal[c.ti].RGBA(); a != 0 {
				t.Errorf("%s: palette entry %d is not transparent", c.name, c.ti)
			}
		}
		got, _, err := collect(src)
		src.Close()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		fr := frame.Bounds()
		for y := 0; y < 10; y++ {
			for x := 0; x < 20; x++ {
				g := color.NRGBAModel.Convert(got.At(x, y))
				want := color.Color(color.NRGBA{})
				if image.Pt(x, y).In(fr) {
					want = color.NRGBAModel.Convert(frame.At(x, y))
				}
				if g != want {
					t.Fatalf("%s: (%d,%d) is %v, want %v", c.name, x, y, g, want)
				}
			}
		}
	}
}

// TestSurplus: data after the last pixel, more codes or more sub-blocks,
// is skipped up to the block terminator, as Pillow reads it (gif.Decode
// reports too much image data): the image is that of the same file without
// it. A real file: the earth.gif of Tk's demos.
func TestSurplus(t *testing.T) {
	p := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i * 7 % 4)
		}
		return b
	}
	trailer := []byte{sTrailer}
	clean := handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(200), 255), 0), trailer)
	cleanI := handGIF(20, 10, 1, nil, 0, 0, 20, 10, fInterlace, nil, 2, append(lzwBlocks(2, p(200), 255), 0), trailer)
	want, err := gif.Decode(bytes.NewReader(clean))
	if err != nil {
		t.Fatal(err)
	}
	wantI, err := gif.Decode(bytes.NewReader(cleanI))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name       string
		data       []byte
		interlaced bool
	}{
		{"more codes", handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(260), 255), 0), trailer), false},
		{"more codes interlaced", handGIF(20, 10, 1, nil, 0, 0, 20, 10, fInterlace, nil, 2, append(lzwBlocks(2, p(201), 255), 0), trailer), true},
		{"more codes in small blocks", handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(400), 3), 0), trailer), false},
		{"extra block of 2", handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(200), 255), 2, 0x55, 0x55, 0), trailer), false},
		{"three extra blocks", handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(200), 255), 1, 0x55, 3, 1, 2, 3, 1, 0xff, 0), trailer), false},
		{"extra block interlaced", handGIF(20, 10, 1, nil, 0, 0, 20, 10, fInterlace, nil, 2, append(lzwBlocks(2, p(200), 255), 2, 0x55, 0x55, 0), trailer), true},
	} {
		if _, err := gif.Decode(bytes.NewReader(c.data)); err == nil {
			t.Fatalf("%s: gif.Decode accepts it", c.name)
		}
		got, _, err := decodeStream(c.data, nil)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		w := want
		if c.interlaced {
			w = wantI
		}
		if err := same(w, got); err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
		// So does the animation reader, frame after frame.
		two := append(bytes.TrimSuffix(c.data, trailer), c.data[13+12:]...)
		if _, err := refDecodeAll(two); err != nil {
			t.Fatalf("%s twice: reference: %v", c.name, err)
		}
		if err := readAnimation(two, nil); err != nil {
			t.Errorf("%s twice: %v", c.name, err)
		}
	}
	// The file ends within the surplus (as earth.gif does), or right after
	// the last pixel: the frame ends there.
	for name, cut := range map[string][]byte{
		"cut in the surplus":       handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(260), 255), 5, 1), nil),
		"cut after the last pixel": handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, lzwBlocks(2, p(200), 255), nil),
		"cut in the extra blocks":  handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, append(lzwBlocks(2, p(200), 255), 2, 0x55, 0x55, 5, 1), nil),
	} {
		got, _, err := decodeStream(cut, nil)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if err := same(want, got); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// But not before it.
	short := handGIF(20, 10, 1, nil, 0, 0, 20, 10, 0, nil, 2, lzwBlocks(2, p(200), 255)[:20], nil)
	if _, _, err := decodeStream(short, nil); err == nil {
		t.Error("cut before the last pixel: no error")
	}
}
