package goimgtools

import (
	"errors"
	"image"
	"image/color"
	"runtime/debug"
	"sync"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// fanOut reads src once for several readers: each of the n sources it
// returns hands out the strips of src, the same ones (which the readers
// must not change), and a strip is read only when every reader has asked
// for it, so that none is kept for a slow one. Each reader runs in a
// goroutine of its own; at most work of them compute at a time, the others
// wait at their next strip. Closing a reader takes it out; src is not
// closed.
func fanOut(src pipeline.Source, n, work int) []pipeline.Source {
	// What the image is, asked once and here: a source may work it out at
	// the first asking, and the readers ask from their goroutines.
	t := &fan{src: src, live: n, sem: make(chan struct{}, max(1, work)),
		bounds: src.Bounds(), model: src.ColorModel(), opaque: pipeline.IsOpaque(src)}
	t.cond.L = &t.mu
	out := make([]pipeline.Source, n)
	for i := range out {
		out[i] = &fanReader{t: t}
	}
	return out
}

type fan struct {
	src    pipeline.Source
	bounds image.Rectangle
	model  color.Model
	opaque bool

	sem  chan struct{}
	mu   sync.Mutex
	cond sync.Cond
	gen  int // the number of the strip held, from 1
	cur  image.Image
	err  error
	want int // readers waiting for the strip after gen
	live int // readers not closed
}

type fanReader struct {
	t       *fan
	seen    int
	working bool
	closed  bool
}

func (r *fanReader) Env() *pipeline.Env      { return pipeline.EnvOf(r.t.src) }
func (r *fanReader) Bounds() image.Rectangle { return r.t.bounds }
func (r *fanReader) ColorModel() color.Model { return r.t.model }
func (r *fanReader) Opaque() bool            { return r.t.opaque }

// read is the next strip of the image. A source that panics must not
// leave the readers waiting on a lock still held: it is an error like
// another.
func (t *fan) read() (m image.Image, err error) {
	defer func() {
		if v := recover(); v != nil {
			m, err = nil, &pipeline.PanicError{Value: v, Stack: debug.Stack()}
		}
	}()
	return t.src.Next()
}

// rest gives the reader's turn to compute to another.
func (r *fanReader) rest() {
	if r.working {
		r.working = false
		<-r.t.sem
	}
}

func (r *fanReader) Next() (image.Image, error) {
	t := r.t
	if r.closed {
		return nil, errors.New("goimgtools: source closed")
	}
	r.rest()
	t.mu.Lock()
	t.want++
	for t.gen == r.seen && t.err == nil {
		if t.want < t.live {
			t.cond.Wait()
			continue
		}
		// Every reader is here: the next strip, read by this one.
		m, err := t.read()
		t.cur, t.err = m, err
		if err == nil {
			t.gen++
		}
		t.want = 0
		t.cond.Broadcast()
	}
	if t.gen == r.seen {
		err := t.err
		t.mu.Unlock()
		return nil, err
	}
	r.seen = t.gen
	m := t.cur
	t.mu.Unlock()
	t.sem <- struct{}{}
	r.working = true
	return m, nil
}

func (r *fanReader) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	r.rest()
	t := r.t
	t.mu.Lock()
	t.live--
	// Those that wait may now be all there are.
	t.cond.Broadcast()
	t.mu.Unlock()
	return nil
}

// eachFrom makes n images from src in one reading of it: build(i, in) builds
// on in, a source of src's strips, the source of image i, which is read to
// its end into working storage (in memory while small, else a temporary
// file); use is then given the images in order. What is made does not
// depend on how many of the builders work at a time.
//
// Where the memory limit does not let the n be built side by side, they are
// made in turn instead (eachInTurn).
func eachFrom(src pipeline.Source, n int, build func(i int, in pipeline.Source) (pipeline.Source, error), use func(i int, img pipeline.Source) error) error {
	env := pipeline.EnvOf(src)
	in := fanOut(src, n, env.Helpers()+1)
	// Built here, before anything is read: what they need at once (their
	// tables) is most of what they take.
	outs := make([]pipeline.Source, n)
	var err error
	for i := range in {
		if outs[i], err = build(i, in[i]); err != nil {
			break
		}
	}
	// With a quarter of the limit gone before a strip is read (counting
	// the write buffer each may come to need for its file), what the n
	// need as they work may not be there, and nothing read can be read
	// again: in turn, then, which takes what one of them takes.
	if b := env.Budget; err != nil || b.Used()+int64(n)*(256<<10) > b.Limit()/4 {
		for i := range in {
			if outs[i] != nil {
				outs[i].Close()
			}
			in[i].Close()
		}
		if err != nil && !errors.Is(err, pipeline.ErrMemoryLimit) {
			return err
		}
		return eachInTurn(src, n, build, use)
	}
	recs := make([]*pipeline.Recording, n)
	errs := make([]error, n)
	defer func() {
		for _, r := range recs {
			if r != nil {
				r.Close()
			}
		}
	}()
	var wg sync.WaitGroup
	for i := range in {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Whatever happens, the others must not wait for this one.
			defer in[i].Close()
			defer outs[i].Close()
			defer func() {
				if v := recover(); v != nil {
					errs[i] = &pipeline.PanicError{Value: v, Stack: debug.Stack()}
				}
			}()
			recs[i], errs[i] = pipeline.Record(outs[i])
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	for i, r := range recs {
		img, err := r.Source()
		if err != nil {
			return err
		}
		err = use(i, img)
		img.Close()
		if err != nil {
			return err
		}
		// Done with: its storage is free for what the next needs.
		r.Close()
		recs[i] = nil
	}
	return nil
}

// eachInTurn is eachFrom with little memory: the image is kept in working
// storage (a temporary file, when it is large) and played back for each of
// the n, one built and used at a time.
func eachInTurn(src pipeline.Source, n int, build func(i int, in pipeline.Source) (pipeline.Source, error), use func(i int, img pipeline.Source) error) error {
	rec, err := pipeline.Record(src)
	if err != nil {
		return err
	}
	defer rec.Close()
	for i := range n {
		in, err := rec.Source()
		if err != nil {
			return err
		}
		out, err := build(i, in)
		if err != nil {
			in.Close()
			return err
		}
		err = use(i, out)
		out.Close()
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
