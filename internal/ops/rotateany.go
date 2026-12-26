package ops

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"sync"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// The stage behind Affine (and RotateBy, which is an Affine): the source
// has to be at hand in any order, so it is first stored in working storage
// (a temporary file beyond its share of the limit), in tiles of 32 x 32
// pixels; what the output rows pass over is read back through a small
// cache of tiles. Each tile begins where the pixels a point is made from
// would no longer all be in the one before: the last columns and rows of a
// tile, one for 2 x 2 pixels and three for 4 x 4, are the first of the next
// again, so that a tile has all the pixels of any point within the image.

const tileSide = 32

type rotated struct {
	src      pipeline.Source
	env      *pipeline.Env
	rect     image.Rectangle
	bgOpaque bool
	band     rgbaBand
	// aff is the transform; the source arrives as NRGBA and is stored as
	// it is (not premultiplied). span is how far the source point moves
	// for each output column.
	aff *affineMap
	// lean is how much of it is along the source's rows, at the least: from 0
	// (straight down) to 1.
	span, lean float64
	// pil, instead of aff: Pillow's transform (see pillowMap).
	pil *pillowMap

	sc             *pipeline.Scratch
	sw, sh         int // source size
	step           int // from one tile to the next: tileSide less what they share
	tilesX, tilesY int
	// The output columns are shared out in parts, each with a cache of
	// its own.
	caches   []*tileCache
	reserved int64
	n, y     int
	loaded   bool
}

// lean is the part of a step of (dx, dy) that is along x (see rotated).
func lean(dx, dy float64) float64 {
	dx, dy = math.Abs(dx), math.Abs(dy)
	if v := dx / (dx + dy); v >= 0 {
		return v
	}
	return 0 // not a number: no step, or one beyond all bounds
}

// tileCache holds some of the tiles of the stored source, read in as they
// are needed and replaced by the clock.
type tileCache struct {
	// The slot of each run of tiles (-1 when not held), the run of each slot,
	// whether a slot was used since the clock hand last passed.
	slotOf []int32
	tileOf []int32
	used   []bool
	data   []uint8
	hand   int
	// A slot holds run tiles, one after another in a row of the source and in
	// the store, read together.
	run int
	// What sampling through it works in: a run of points, and the pixels
	// around one that is at the edge of the image.
	xs, ys [sampleRun]float64
	patch  [4 * (3*tileSide + 8)]uint8
	w      window
}

// sampleRun is how many points are sampled at a time.
const sampleRun = 128

func newTileCache(nTiles, slots, run int) *tileCache {
	c := &tileCache{run: run, slotOf: make([]int32, (nTiles+run-1)/run), tileOf: make([]int32, slots), used: make([]bool, slots),
		data: make([]uint8, slots*run*tileBytes)}
	for i := range c.slotOf {
		c.slotOf[i] = -1
	}
	for i := range c.tileOf {
		c.tileOf[i] = -1
	}
	return c
}

// columns is the range of output columns of part p.
func (t *rotated) columns(p int) (int, int) {
	ow, parts := t.rect.Dx(), len(t.caches)
	return p * ow / parts, (p + 1) * ow / parts
}

func (t *rotated) Env() *pipeline.Env      { return t.env }
func (t *rotated) Bounds() image.Rectangle { return t.rect }
func (t *rotated) ColorModel() color.Model {
	if t.pil != nil || t.aff != nil && t.aff.float {
		return color.NRGBAModel
	}
	return color.RGBAModel
}
func (t *rotated) Opaque() bool { return t.bgOpaque && pipeline.IsOpaque(t.src) }

func (t *rotated) Close() error {
	if t.sc != nil {
		t.sc.Close()
		t.sc = nil
	}
	t.band.release()
	t.env.Budget.Release(t.reserved)
	t.reserved, t.caches = 0, nil
	return t.src.Close()
}

func (t *rotated) reserve(n int64, what string) error {
	if err := t.env.Budget.Reserve(n, what); err != nil {
		return err
	}
	t.reserved += n
	return nil
}

const tileBytes = tileSide * tileSide * 4

// load stores the source in tiles.
func (t *rotated) load() error {
	b := t.src.Bounds()
	t.sw, t.sh = b.Dx(), b.Dy()
	shared := 0
	if t.aff != nil {
		shared = samplerSide(t.aff.interp, AffineBilinear, AffineBicubic) - 1
	} else {
		shared = samplerSide(t.pil.filter, PillowBilinear, PillowBicubic) - 1
	}
	t.step = tileSide - shared
	t.tilesX = max(1, (t.sw-shared+t.step-1)/t.step)
	t.tilesY = max(1, (t.sh-shared+t.step-1)/t.step)
	nTiles := t.tilesX * t.tilesY
	// A row of tiles is gathered, laid out as it is stored (tile after
	// tile, each row after row), and written in one go.
	rowsBytes := int64(t.tilesX) * tileBytes
	if err := t.reserve(rowsBytes+int64(nTiles)*4, "rotation tiles"); err != nil {
		return err
	}
	gather := make([]uint8, rowsBytes)
	var err error
	if t.sc, err = pipeline.NewScratch(t.env, int64(nTiles)*tileBytes); err != nil {
		return err
	}
	conv := rgbaBand{env: t.env}
	defer conv.release()
	flush := func(ty int) error {
		if _, err := t.sc.WriteAt(gather, int64(ty*t.tilesX)*tileBytes); err != nil {
			return err
		}
		// The next row of tiles begins with the last rows of this one.
		for tile := gather; len(tile) > 0; tile = tile[tileBytes:] {
			n := copy(tile, tile[4*tileSide*t.step:tileBytes])
			clear(tile[n:tileBytes])
		}
		return nil
	}
	ty := 0 // the row of tiles being gathered
	y := 0
	for {
		s, err := t.src.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		r := s.Bounds()
		var pix []uint8
		var stride int
		if n, ok := s.(*image.NRGBA); ok && (t.aff != nil || t.pil != nil) {
			pix, stride = n.Pix[n.PixOffset(b.Min.X, r.Min.Y):], n.Stride
		} else {
			dst, err := conv.get(r)
			if err != nil {
				return err
			}
			draw.Draw(dst, r, s, r.Min, draw.Src)
			pix, stride = dst.Pix[dst.PixOffset(b.Min.X, r.Min.Y):], dst.Stride
		}
		for sy := r.Min.Y; sy < r.Max.Y; sy++ {
			if y == t.sh {
				return errors.New("goimgtools: source has more rows than its bounds")
			}
			// Row y of the image is row ry of each tile of the row.
			src := pix[(sy-r.Min.Y)*stride:][:4*t.sw]
			ry := y - ty*t.step
			for tx := 0; tx < t.tilesX; tx++ {
				x0 := tx * t.step
				x1 := min(x0+tileSide, t.sw)
				d := gather[tx*tileBytes+ry*tileSide*4:]
				n := copy(d, src[4*x0:4*x1])
				if t.pil != nil && t.pil.premul {
					pilPremul(d[:n])
				}
			}
			y++
			if ry == tileSide-1 || y == t.sh {
				if err := flush(ty); err != nil {
					return err
				}
				ty++
			}
		}
	}
	if y != t.sh {
		return io.ErrUnexpectedEOF
	}
	// With helpers the output columns are shared out, in parts at least
	// 256 pixels wide. The cache of a part holds what the line of its
	// columns of an output row passes through the source, twice over, and
	// a little more.
	parts := max(1, min(t.env.Helpers()+1, t.rect.Dx()/256))
	t.caches = make([]*tileCache, parts)
	for p := range t.caches {
		t.caches[p] = &tileCache{}
		x0, x1 := t.columns(p)
		span := int(math.Ceil(float64(x1-x0)*t.span/float64(t.step))) + 4
		// Two tiles are read at a time (in half as many calls to the system,
		// the greater part of what a small read costs), but where the line
		// goes nearly straight down: it could then run along the seam between
		// two pairs, and need twice as many slots as there are.
		run := 1
		if t.lean >= 1.0/7 && float64(x1-x0)*t.span*t.lean >= 4*tileSide {
			run = 2
		}
		slots := min((nTiles+run-1)/run, (2*span+8)/run)
		if err := t.reserve(int64(slots)*int64(run*tileBytes+5)+int64(nTiles)*4, "rotation tile cache"); err != nil {
			return err
		}
		t.caches[p] = newTileCache(nTiles, slots, run)
	}
	t.n = pipeline.StripRows(int64(t.rect.Dx())*4, t.rect.Dy())
	t.loaded = true
	return nil
}

// tile returns the pixels of tile ti, reading it from sc into the cache if
// needed. (Reading a Scratch from several goroutines at once is safe.)
func (c *tileCache) tile(sc *pipeline.Scratch, ti int) ([]uint8, error) {
	run, in := ti/c.run, ti%c.run*tileBytes
	if s := c.slotOf[run]; s >= 0 {
		c.used[s] = true
		return c.data[int(s)*c.run*tileBytes+in:][:tileBytes], nil
	}
	// The clock: the first slot not used since the hand last passed.
	for c.used[c.hand] {
		c.used[c.hand] = false
		c.hand = (c.hand + 1) % len(c.tileOf)
	}
	s := c.hand
	c.hand = (c.hand + 1) % len(c.tileOf)
	if old := c.tileOf[s]; old >= 0 {
		c.slotOf[old] = -1
	}
	buf := c.data[s*c.run*tileBytes:][:c.run*tileBytes]
	at := int64(run) * int64(len(buf))
	if _, err := sc.ReadAt(buf[:min(int64(len(buf)), sc.Size()-at)], at); err != nil {
		c.tileOf[s] = -1
		return nil, err
	}
	c.tileOf[s], c.slotOf[run], c.used[s] = int32(run), int32(s), true
	return buf[in:][:tileBytes], nil
}

// pixel returns the pixel (as it is stored) at (x, y) through cache c, or nil
// when it is outside the source.
func (t *rotated) pixel(c *tileCache, x, y int) ([]uint8, error) {
	if x < 0 || y < 0 || x >= t.sw || y >= t.sh {
		return nil, nil
	}
	tx, ty := min(int(uint32(x)/uint32(t.step)), t.tilesX-1), min(int(uint32(y)/uint32(t.step)), t.tilesY-1)
	tl, err := c.tile(t.sc, ty*t.tilesX+tx)
	if err != nil {
		return nil, err
	}
	o := ((y-ty*t.step)*tileSide + x - tx*t.step) * 4
	return tl[o : o+4 : o+4], nil
}

func (t *rotated) Next() (image.Image, error) {
	if !t.loaded {
		if err := t.load(); err != nil {
			return nil, err
		}
	}
	oh := t.rect.Dy()
	if t.y >= oh {
		return nil, io.EOF
	}
	y1 := min(t.y+t.n, oh)
	r := image.Rect(0, t.y, t.rect.Dx(), y1)
	out, err := t.band.get(r)
	if err != nil {
		return nil, err
	}
	var failed error
	var mu sync.Mutex
	if t.pil != nil {
		t.pil.startRows(t.y, y1)
	}
	t.env.Parallel(len(t.caches), func(p int) {
		x0, x1 := t.columns(p)
		render := t.renderAffine
		if t.pil != nil {
			render = t.renderPillow
		}
		if err := render(out, x0, x1, t.caches[p]); err != nil {
			mu.Lock()
			if failed == nil {
				failed = err
			}
			mu.Unlock()
		}
	})
	if failed != nil {
		return nil, failed
	}
	t.y = y1
	if t.pil != nil || t.aff != nil && t.aff.float {
		return &image.NRGBA{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect}, nil
	}
	return out, nil
}
