package pipeline

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime/debug"
	"sync/atomic"
)

// asyncBuffers is how many strips an Async stage holds: one being read by
// the consumer, one waiting, one being filled.
const asyncBuffers = 3

type asyncBuf struct {
	band  image.Image // the allocation, rows starting at 0
	typ   string      // the strip type it was made for
	bytes int64
	mem   []byte // what band is made of, for the types remake knows
}

// largestStrip is implemented by a source whose strips differ in type: the
// bytes of the largest it mostly has, for buffers that serve them all.
type largestStrip interface{ LargestStrip() int }

// remake makes band an image like m of the rows r, counted from 0, in the
// memory it has: strips that change between YCbCr and RGBA, as those of a
// JPEG with an overlay do, need no new memory for each change. It returns
// false for another type, or a corner left of 0, and else the bytes that
// takes, more than there are when band is not made.
func (b *asyncBuf) remake(m image.Image, r image.Rectangle) (need int, ok bool) {
	w, h := r.Dx(), r.Dy()
	if r.Min.X < 0 {
		return 0, false
	}
	switch p := m.(type) {
	case *image.RGBA:
		if need = 4 * w * h; need <= len(b.mem) {
			b.band = &image.RGBA{Pix: b.mem[:need:need], Stride: 4 * w, Rect: r}
		}
		return need, true
	case *image.YCbCr:
		// The planes one after the other, their sizes as image.NewYCbCr's.
		cw, ch := chromaSize(p.SubsampleRatio, r)
		n, c := w*h, cw*ch
		if need = n + 2*c; need <= len(b.mem) {
			b.band = &image.YCbCr{Y: b.mem[:n:n], Cb: b.mem[n : n+c : n+c], Cr: b.mem[n+c : need : need],
				YStride: w, CStride: cw, SubsampleRatio: p.SubsampleRatio, Rect: r}
		}
		return need, true
	}
	return 0, false
}

// chromaSize is how many chroma samples an image of r with corners not
// negative has across and down.
func chromaSize(ratio image.YCbCrSubsampleRatio, r image.Rectangle) (w, h int) {
	x0, x1 := chromaCols(r, ratio)
	w, h = x1-x0, r.Dy()
	switch ratio {
	case image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio410:
		h = (r.Max.Y+1)/2 - r.Min.Y/2
	}
	return w, h
}

type asyncItem struct {
	buf  *asyncBuf
	view image.Image
	err  error
}

type async struct {
	src      Source
	env      *Env
	opaque   bool
	out      chan asyncItem
	free     chan *asyncBuf
	stop     chan struct{}
	exited   chan struct{}
	started  bool
	closed   bool
	cur      *asyncBuf
	err      error
	reserved int64 // owned by the goroutine while it runs
	// With shared helpers (Env.ShareHelpers):
	helpers *helperSet
	hungry  atomic.Bool // the consumer waits for a strip
	halted  atomic.Bool // closed
}

// Async runs src in its own goroutine, so the stages before it and the
// stages after it use one CPU core each. Strips are copied into a small
// fixed set of buffers (three strips), which is all the extra memory it
// needs; the producer stops and waits whenever the consumer falls behind.
// Strips, errors and their order are exactly those of src.
//
// The goroutine starts with the first Next and ends at Close.
func Async(src Source) Source {
	a := &async{
		src:    src,
		env:    EnvOf(src),
		opaque: IsOpaque(src),
		out:    make(chan asyncItem, asyncBuffers-2),
		free:   make(chan *asyncBuf, asyncBuffers),
		stop:   make(chan struct{}),
		exited: make(chan struct{}),
	}
	if h := a.env.helpers; h != nil && h.shared {
		a.helpers = h
	}
	for i := 0; i < asyncBuffers; i++ {
		a.free <- &asyncBuf{}
	}
	return a
}

func (a *async) Env() *Env               { return a.env }
func (a *async) Bounds() image.Rectangle { return a.src.Bounds() }
func (a *async) ColorModel() color.Model { return a.src.ColorModel() }
func (a *async) Opaque() bool            { return a.opaque }

func (a *async) send(it asyncItem) bool {
	select {
	case a.out <- it:
		return true
	case <-a.stop:
		return false
	}
}

func (a *async) run() {
	defer close(a.exited)
	// A panic here would end the whole program: no caller can recover what
	// happens in a goroutine it did not start. It becomes the error of the
	// stage instead.
	defer func() {
		if v := recover(); v != nil {
			p, ok := v.(*PanicError) // raised again by Parallel
			if !ok {
				p = &PanicError{Value: v, Stack: debug.Stack()}
			}
			a.send(asyncItem{err: p})
		}
	}()
	// With shared helpers (Env.ShareHelpers) the goroutine works on one of
	// them from work to done, or on the core of the consumer waiting for it.
	own := false
	work := func() (ok bool) {
		if a.helpers == nil || own {
			return true
		}
		own, ok = a.helpers.acquire(&a.hungry, &a.halted)
		return ok
	}
	done := func() {
		if own {
			own = false
			a.helpers.give()
		}
	}
	defer done()
	for {
		if !work() {
			return
		}
		m, err := a.src.Next()
		if err != nil {
			done()
			a.send(asyncItem{err: err})
			return
		}
		var buf *asyncBuf
		select {
		case buf = <-a.free:
		default:
			done() // it may be long until there is one
		}
		if buf == nil {
			select {
			case buf = <-a.free:
			case <-a.stop:
				return
			}
			if !work() {
				return
			}
		}
		r := m.Bounds()
		typ := fmt.Sprintf("%T", m)
		if buf.band == nil || buf.typ != typ || buf.band.Bounds().Dy() < r.Dy() ||
			buf.band.Bounds().Min.X != r.Min.X || buf.band.Bounds().Max.X != r.Max.X {
			full := image.Rect(r.Min.X, 0, r.Max.X, r.Dy())
			size, known := buf.remake(m, full)
			if !known || size > len(buf.mem) {
				a.env.Budget.Release(buf.bytes)
				a.reserved -= buf.bytes
				buf.band, buf.mem, buf.bytes = nil, nil, 0
				need := BandBytes(m, full)
				larger := false
				if l, ok := a.src.(largestStrip); ok && known {
					if n := l.LargestStrip(); int64(n) > need && a.env.Budget.TryReserveWork(int64(n)) {
						size, need, larger = n, int64(n), true
					}
				}
				if !larger {
					if err := a.env.Budget.Reserve(need, "strip buffer between threads"); err != nil {
						a.send(asyncItem{err: err})
						return
					}
				}
				a.reserved += need
				buf.bytes = need
				if known {
					buf.mem = make([]byte, size)
					buf.remake(m, full)
				} else {
					buf.band = NewBand(m, full)
				}
			}
			buf.typ = typ
		}
		view := Relabel(buf.band, r)
		CopyRows(view, m, r.Min.Y, r.Max.Y)
		done()
		a.hungry.Store(false)
		if !a.send(asyncItem{buf: buf, view: view}) {
			return
		}
	}
}

func (a *async) Next() (image.Image, error) {
	if a.err != nil {
		return nil, a.err
	}
	if !a.started {
		a.started = true
		go a.run()
	}
	if a.cur != nil {
		a.free <- a.cur // never blocks: there are asyncBuffers slots
		a.cur = nil
	}
	var it asyncItem
	select {
	case it = <-a.out:
	default:
		if a.helpers != nil {
			a.hungry.Store(true)
			a.helpers.signal()
		}
		it = <-a.out
		a.hungry.Store(false)
	}
	if it.err != nil {
		a.err = it.err
		return nil, it.err
	}
	a.cur = it.buf
	return it.view, nil
}

func (a *async) Close() error {
	if !a.closed {
		a.closed = true
		a.halted.Store(true)
		if a.helpers != nil {
			a.helpers.signal()
		}
		close(a.stop)
		if a.started {
			<-a.exited
		}
		a.env.Budget.Release(a.reserved)
		a.reserved = 0
	}
	if a.err == nil {
		a.err = errors.New("goimgtools: source closed")
	}
	return a.src.Close()
}

// PanicError is the error a panic inside a run is turned into: a bug in a
// decoder, an operation or an encoder (the library's or one supplied to
// it) that an input brought out. A run never panics; it returns this, so
// that a program processing files it does not control keeps running, and
// working storage is cleaned up as after any other error.
type PanicError struct {
	Value any    // what was passed to panic
	Stack []byte // the stack of the goroutine that panicked
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("goimgtools: internal error: panic: %v", e.Value)
}
