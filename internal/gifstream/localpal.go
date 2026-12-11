package gifstream

import (
	"errors"
	"image"
	"image/color"
	"io"
	"slices"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// An animation whose frames each have at most 256 colours, but more than
// 256 together, is written without loss with a palette per frame (a local
// colour table), as GIF makers that choose a palette for every frame write
// them, instead of with one palette chosen for all the frames, which would
// change pixels and, the colours being fewer than the frames need, make
// the file larger too. frameTee counts the colours of the frames as the
// quantizer reads them, so that this can be decided once they are all
// read; the frames are then written from the rows the quantizer stored
// (quant's Stored), not from a copy of them.

// noColour is the key of a transparent pixel.
const noColour = 0

// colourKey is the key of a pixel made all or nothing (see store).
func colourKey(r, g, b, a uint8) uint32 {
	if a < 0x80 {
		return noColour
	}
	return 1<<24 | uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}

// frameTee passes the frames (one under the other, as animFrames hands them
// out, with what stays as it was made transparent) on to the quantizer,
// and counts the colours written of each.
type frameTee struct {
	src pipeline.Source
	fh  int
	// For each frame: the colours of its changed pixels (up to 257), and
	// whether it has transparent pixels.
	written []int16
	transp  []bool
	set     map[uint32]struct{} // of the frame being read
	setK    int
	all     map[uint32]struct{} // of every frame, up to 257
}

func newFrameTee(src pipeline.Source, fh, frames int) *frameTee {
	return &frameTee{src: src, fh: fh, all: map[uint32]struct{}{},
		written: make([]int16, frames), transp: make([]bool, frames), set: map[uint32]struct{}{}, setK: -1}
}

func (t *frameTee) Env() *pipeline.Env      { return t.src.Env() }
func (t *frameTee) Bounds() image.Rectangle { return t.src.Bounds() }
func (t *frameTee) ColorModel() color.Model { return t.src.ColorModel() }
func (t *frameTee) Close() error            { return t.src.Close() }

func (t *frameTee) Next() (image.Image, error) {
	m, err := t.src.Next()
	if err != nil {
		return m, err
	}
	p := m.(*image.NRGBA)
	b := p.Rect
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := p.Pix[p.PixOffset(b.Min.X, y):][:4*b.Dx()]
		if k := y / t.fh; k != t.setK {
			clear(t.set)
			t.setK = k
		}
		for i := 0; i < len(row); i += 4 {
			c := colourKey(row[i], row[i+1], row[i+2], row[i+3])
			if c == noColour {
				t.transp[t.setK] = true
			} else if len(t.set) <= 256 {
				t.set[c] = struct{}{}
			}
			if len(t.all) <= 256 {
				t.all[c] = struct{}{}
			}
		}
		t.written[t.setK] = int16(len(t.set))
	}
	return m, nil
}

// local tells whether the frames are to be written with palettes of their
// own: together more than 256 colours, but each frame can be written
// without loss in 256 (see writeLocal).
func (t *frameTee) local(infos []frameInfo) bool {
	if len(t.all) <= 256 {
		return false // one palette loses nothing
	}
	for k, in := range infos {
		n := int(t.written[k])
		if t.transp[k] {
			n++
		}
		if n > 256 && (!in.diff || in.colours > 256) {
			return false
		}
	}
	return true
}

// writeLocal writes the animation from the frames as stored (their rows of
// RGBA, one frame under the other), each frame with a palette of its own:
// every pixel as it is. A frame written as what changed is
// written whichever way of the three (see waysOf) codes smallest, of
// those whose colours fit in a palette; the colours of the pixels left as
// they were are what the picture shows. plan says how each frame is
// written, as EncodeAnimation decides it.
func (t *frameTee) writeLocal(w io.Writer, env *pipeline.Env, stored *pipeline.Spill, o AnimOptions, fw int, infos []frameInfo, plan func(k int) (image.Rectangle, byte, int)) error {
	aw, err := NewAnimWriter(w, AnimConfig{Width: fw, Height: t.fh, LoopCount: o.LoopCount, Lossy: o.Lossy, Effort: o.Effort})
	if err != nil {
		return err
	}
	px := int64(fw) * int64(t.fh)
	need := 4*px + 4*px + 3*px + int64(fw)*4 + 64<<10
	if err := env.Budget.Reserve(need, "animation frame"); err != nil {
		return err
	}
	defer env.Budget.Release(need)
	defer aw.shareTrials(env)()
	screen := make([]uint32, px) // what the picture shows
	keys := make([]uint32, 0, px)
	row := make([]byte, 4*fw)
	var bufs [3][]byte
	chunk := make([]uint32, 1024) // see wayReader
	colours := new(colourTable)
	rd := pipeline.NewSeqReader(stored, 0, stored.Size(), 64<<10)
	prevDisposal := byte(disposalBackground)
	for k := range infos {
		rect, disposal, delay := plan(k)
		keys = keys[:0]
		for y := 0; y < t.fh; y++ {
			if err := rd.ReadFull(row); err != nil {
				return err
			}
			if y < rect.Min.Y || y >= rect.Max.Y {
				continue
			}
			seg := row[4*rect.Min.X : 4*rect.Max.X]
			for i := 0; i < len(seg); i += 4 {
				keys = append(keys, colourKey(seg[i], seg[i+1], seg[i+2], seg[i+3]))
			}
		}
		if infos[k].merged {
			continue // the frame before shows longer
		}
		// The ways to write the frame, as colour keys: as it is, and, for
		// a frame of changes, with no transparency or with it over runs.
		n := 1
		if k > 0 && infos[k].diff && prevDisposal == disposalNone {
			n = 3
		}
		var ways []way
		for i := range n {
			wr := wayReader{way: i, keys: keys, r: rect, screen: screen, sw: fw}
			pal, ti := paletteOf(&wr, chunk, colours)
			if len(pal) > 256 {
				continue
			}
			if cap(bufs[i]) < len(keys) {
				bufs[i] = make([]byte, 0, len(keys))
			}
			pix := bufs[i][:0]
			wr.start()
			for m := wr.read(chunk); m > 0; m = wr.read(chunk) {
				for _, c := range chunk[:m] {
					pix = append(pix, colours.get(c))
				}
			}
			bufs[i] = pix
			ways = append(ways, way{pix, pal, ti})
		}
		if len(ways) == 0 {
			return errLocalPalette
		}
		best, policy, err := aw.smallest(true, rect, ways)
		if err != nil {
			return err
		}
		info := FrameInfo{Delay: delay, Disposal: disposal, Transparent: best.ti >= 0, TransparentIndex: byte(max(best.ti, 0)), ClearPolicy: policy}
		if err := aw.WriteFrame(&pixelsSource{rect: rect, pal: best.pal, pix: best.pix, env: env}, info); err != nil {
			return err
		}
		for y := rect.Min.Y; y < rect.Max.Y; y++ {
			dst := screen[y*fw+rect.Min.X:][:rect.Dx()]
			for x := range dst {
				c := keys[(y-rect.Min.Y)*rect.Dx()+x]
				switch {
				case disposal == disposalBackground:
					dst[x] = noColour
				case c != noColour:
					dst[x] = c
				}
			}
		}
		prevDisposal = disposal
	}
	return aw.Close()
}

// wayReader hands out the colour keys of a way of writing a frame, a chunk
// at a time: way 0 the keys as they are; for a frame of changes (its
// unchanged pixels transparent), way 1 with those pixels as the picture
// shows them instead, and way 2 with transparency only over stretches of
// them of more than one colour (see waysOfIndices). They are worked out as
// they are handed out: kept, the two took eight bytes a pixel.
type wayReader struct {
	way    int
	keys   []uint32
	r      image.Rectangle
	screen []uint32
	sw     int
	i      int    // the next key
	x, y   int    // where it is on the screen, once started
	run    int    // keys left of the stretch being handed out (way 2)
	runC   uint32 // what they are handed out as
}

// start goes back to the first key; read starts from there.
func (w *wayReader) start() {
	w.i, w.x, w.y, w.run = 0, w.r.Min.X, w.r.Min.Y, 0
}

// step moves the place on the screen on by one key.
func (w *wayReader) step() {
	if w.x++; w.x == w.r.Max.X {
		w.x, w.y = w.r.Min.X, w.y+1
	}
}

// read puts the next keys in buf and returns how many; 0 after the last.
func (w *wayReader) read(buf []uint32) int {
	n := 0
	switch w.way {
	case 0:
		n = copy(buf, w.keys[w.i:])
		w.i += n
	case 1:
		for ; n < len(buf) && w.i < len(w.keys); n++ {
			c := w.keys[w.i]
			if c == noColour {
				c = w.screen[w.y*w.sw+w.x]
			}
			buf[n] = c
			w.i++
			w.step()
		}
	default:
		for n < len(buf) {
			if w.run > 0 {
				k := min(w.run, len(buf)-n)
				for j := range k {
					buf[n+j] = w.runC
				}
				n, w.run = n+k, w.run-k
				continue
			}
			if w.i == len(w.keys) {
				break
			}
			if c := w.keys[w.i]; c != noColour {
				buf[n] = c
				n++
				w.i++
				w.step()
				continue
			}
			// A stretch of unchanged pixels: as shown if all show one
			// colour, transparent otherwise.
			first := w.screen[w.y*w.sw+w.x]
			c, j := first, w.i
			for ; j < len(w.keys) && w.keys[j] == noColour; j++ {
				if w.screen[w.y*w.sw+w.x] != first {
					c = noColour
				}
				w.step()
			}
			w.run, w.runC, w.i = j-w.i, c, j
		}
	}
	return n
}

// paletteOf returns the palette of the colour keys w hands out from the
// start (sorted, the transparent entry last when there is one), the index
// of each key and the transparent index (-1 for none), reading them through
// chunk. The palette may come out longer than 256.
func paletteOf(w *wayReader, chunk []uint32, index *colourTable) (color.Palette, int) {
	index.reset()
	w.start()
read:
	for m := w.read(chunk); m > 0; m = w.read(chunk) {
		for _, c := range chunk[:m] {
			if index.add(c) && index.n > 257 {
				break read
			}
		}
	}
	sorted := make([]uint32, 0, index.n)
	for _, k := range index.keys {
		if k != 0 {
			sorted = append(sorted, uint32(k))
		}
	}
	slices.Sort(sorted) // noColour first, when there
	pal := make(color.Palette, 0, len(sorted))
	ti := -1
	for _, c := range sorted {
		if c != noColour {
			index.set(c, byte(len(pal)))
			pal = append(pal, color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 0xff})
		}
	}
	if len(sorted) > 0 && sorted[0] == noColour {
		ti = len(pal)
		index.set(noColour, byte(ti))
		pal = append(pal, color.RGBA{})
	}
	if len(pal) == 0 {
		pal = append(pal, color.RGBA{})
	}
	return pal, ti
}

// colourTable holds the colour keys of a frame, up to a few hundred, and
// their indices in its palette: open addressing in 1024 places, a place
// holding 1<<32 | key (0 for none).
type colourTable struct {
	keys [1024]uint64
	idx  [1024]byte
	n    int
}

func (t *colourTable) reset() {
	clear(t.keys[:])
	t.n = 0
}

// place is where c is, or would go.
func (t *colourTable) place(c uint32) int {
	h := int(c * 0x9e3779b1 >> 22)
	for {
		if k := t.keys[h]; k == 0 || uint32(k) == c {
			return h
		}
		h = (h + 1) & 1023
	}
}

// add puts c in, if it is not there and there is room (some places are
// always left empty), and reports whether it did.
func (t *colourTable) add(c uint32) bool {
	h := t.place(c)
	if t.keys[h] != 0 || t.n >= 512 {
		return false
	}
	t.keys[h] = 1<<32 | uint64(c)
	t.n++
	return true
}

func (t *colourTable) set(c uint32, i byte) { t.idx[t.place(c)] = i }

// get is the index of c, which must be in.
func (t *colourTable) get(c uint32) byte { return t.idx[t.place(c)] }

var errLocalPalette = errors.New("goimgtools: gif: internal error: a frame does not fit a palette of its own")
