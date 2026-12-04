package pngstream

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// pngChunk is a whole chunk: length, type, data, CRC.
func pngChunk(typ string, data []byte) []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	b = append(append(b, typ...), data...)
	return binary.BigEndian.AppendUint32(b, crc32.ChecksumIEEE(b[4:]))
}

// TestTRNSWithAlpha: a tRNS chunk in an image with an alpha channel, which
// the specification does not allow, is ignored, as Pillow reads such files:
// the image is the same as without it, still and as an APNG frame. Tencent's
// APNG stickers are RGBA with a PLTE and a tRNS (47 files on one machine,
// whose pixels are then Pillow's; image/png rejects them as chunks out of
// order).
func TestTRNSWithAlpha(t *testing.T) {
	const w, h = 7, 5
	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	rgba16 := image.NewNRGBA64(rgba.Rect)
	ga := make([]byte, 0, h*(1+2*w))
	for y := 0; y < h; y++ {
		ga = append(ga, 0)
		for x := 0; x < w; x++ {
			c := color.NRGBA{uint8(x * 40), uint8(y * 50), uint8(x * y * 9), uint8(255 - x*30)}
			rgba.SetNRGBA(x, y, c)
			rgba16.SetNRGBA64(x, y, color.NRGBA64{uint16(c.R) * 257, uint16(c.G) * 257, uint16(c.B) * 257, uint16(c.A)*257 + 1})
			ga = append(ga, c.R, c.A)
		}
	}
	encode := func(m image.Image) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, m); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	// Grey with alpha, which image/png does not write.
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(ga)
	zw.Close()
	ihdr := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, w), h)
	gaFile := append([]byte("\x89PNG\r\n\x1a\n"), pngChunk("IHDR", append(ihdr, 8, 4, 0, 0, 0))...)
	gaFile = append(append(gaFile, pngChunk("IDAT", z.Bytes())...), pngChunk("IEND", nil)...)

	plte := pngChunk("PLTE", []byte{1, 2, 3, 4, 5, 6, 7, 8, 9})
	for name, clean := range map[string][]byte{"rgba": encode(rgba), "rgba16": encode(rgba16), "grey+alpha": gaFile} {
		want, err := decodeStream(clean)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for what, extra := range map[string][]byte{
			"tRNS":       pngChunk("tRNS", []byte{0, 1, 0, 2, 0, 3}),
			"PLTE, tRNS": append(append([]byte(nil), plte...), pngChunk("tRNS", []byte{0, 0x80, 0xff})...),
			"short tRNS": pngChunk("tRNS", []byte{9}),
		} {
			if name == "grey+alpha" && what == "PLTE, tRNS" {
				continue // a PLTE is not allowed in grey (none on the machine either)
			}
			data := append(append(append([]byte(nil), clean[:33]...), extra...), clean[33:]...)
			got, err := decodeStream(data)
			if err != nil {
				t.Errorf("%s with %s: %v", name, what, err)
				continue
			}
			samePixels(t, name+" with "+what, want, got)
		}
	}

	// An APNG of one frame, RGBA with a PLTE and a tRNS.
	clean := encode(rgba)
	var idat []byte
	for p := 8; p < len(clean); {
		n := int(binary.BigEndian.Uint32(clean[p:]))
		if string(clean[p+4:p+8]) == "IDAT" {
			idat = append(idat, clean[p:p+12+n]...)
		}
		p += 12 + n
	}
	actl := pngChunk("acTL", []byte{0, 0, 0, 1, 0, 0, 0, 0})
	fctl := binary.BigEndian.AppendUint32(nil, 0)
	fctl = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(fctl, w), h)
	fctl = append(fctl, make([]byte, 8)...)
	fctl = append(fctl, 0, 1, 0, 10, 0, 0)
	apng := append(append([]byte(nil), clean[:33]...), actl...)
	apng = append(append(apng, plte...), pngChunk("tRNS", []byte{0, 0x80})...)
	apng = append(append(apng, pngChunk("fcTL", fctl)...), idat...)
	apng = append(apng, pngChunk("IEND", nil)...)
	a, err := OpenAnimation(bytes.NewReader(apng), int64(len(apng)), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	src, _, err := a.NextFrame()
	if err != nil {
		t.Fatal(err)
	}
	got, err := pipeline.Collect(src)
	src.Close()
	if err != nil {
		t.Fatal(err)
	}
	samePixels(t, "APNG frame", rgba, got)
}
