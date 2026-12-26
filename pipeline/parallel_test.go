package pipeline

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestParallel: every call is made once; without helpers in order on the
// calling goroutine; with them never more helpers busy than were given,
// however many goroutines call at once; a panic comes back to the caller
// and every helper is given back.
func TestParallel(t *testing.T) {
	env := NewEnv(0, t.TempDir())
	var order []int
	env.Parallel(5, func(i int) { order = append(order, i) })
	if len(order) != 5 || order[0] != 0 || order[4] != 4 {
		t.Fatalf("without helpers: %v", order)
	}

	for _, helpers := range []int{1, 3, 7} {
		env := NewEnv(0, t.TempDir())
		env.SetHelpers(helpers)
		if env.Helpers() != helpers {
			t.Fatalf("Helpers() = %d, want %d", env.Helpers(), helpers)
		}
		const callers = 3
		var busy, worst atomic.Int32
		var counts [callers][40]atomic.Int32
		var wg sync.WaitGroup
		for c := 0; c < callers; c++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				env.Parallel(40, func(i int) {
					n := busy.Add(1)
					for w := worst.Load(); n > w && !worst.CompareAndSwap(w, n); w = worst.Load() {
					}
					time.Sleep(200 * time.Microsecond)
					counts[c][i].Add(1)
					busy.Add(-1)
				})
			}()
		}
		wg.Wait()
		for c := range counts {
			for i := range counts[c] {
				if n := counts[c][i].Load(); n != 1 {
					t.Fatalf("helpers %d: caller %d call %d made %d times", helpers, c, i, n)
				}
			}
		}
		if w := int(worst.Load()); w > callers+helpers {
			t.Errorf("helpers %d: %d calls ran at once, at most %d may", helpers, w, callers+helpers)
		}
		if int(env.helpers.free.Load()) != helpers {
			t.Errorf("helpers %d: %d given back", helpers, int(env.helpers.free.Load()))
		}
	}

	// A panic, on a helper or on the caller, comes back as a *PanicError.
	env = NewEnv(0, t.TempDir())
	env.SetHelpers(3)
	for _, at := range []int{0, 5, 19} {
		func() {
			defer func() {
				v := recover()
				var p *PanicError
				if err, ok := v.(error); !ok || !errors.As(err, &p) || p.Value != "boom" {
					t.Errorf("panic at %d came back as %v", at, v)
				}
			}()
			env.Parallel(20, func(i int) {
				time.Sleep(100 * time.Microsecond)
				if i == at {
					panic("boom")
				}
			})
			t.Errorf("panic at %d not raised again", at)
		}()
		if int(env.helpers.free.Load()) != 3 {
			t.Errorf("after the panic at %d: %d of 3 helpers given back", at, int(env.helpers.free.Load()))
		}
	}

	// Inside a call: no deadlock, every inner call made.
	var inner atomic.Int32
	done := make(chan struct{})
	go func() {
		env.Parallel(6, func(int) { env.Parallel(6, func(int) { inner.Add(1) }) })
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Parallel inside Parallel did not finish")
	}
	if inner.Load() != 36 {
		t.Errorf("%d inner calls, want 36", inner.Load())
	}
	env.Parallel(0, func(int) { t.Error("called for n = 0") })
}

// TestGo: work handed to Go runs on a helper while one is free and on the
// caller otherwise, never on more helpers than given; its panic comes back
// from the wait function.
func TestGo(t *testing.T) {
	env := NewEnv(0, t.TempDir())
	ran := false
	env.Go(func() { ran = true })() // no helpers: at once
	if !ran {
		t.Fatal("without helpers fn did not run at once")
	}
	env.SetHelpers(2)
	var busy, worst atomic.Int32
	var waits []func()
	for i := 0; i < 20; i++ {
		waits = append(waits, env.Go(func() {
			n := busy.Add(1)
			for w := worst.Load(); n > w && !worst.CompareAndSwap(w, n); w = worst.Load() {
			}
			time.Sleep(time.Millisecond)
			busy.Add(-1)
		}))
	}
	for _, w := range waits {
		w()
	}
	// Two helpers and the caller.
	if w := worst.Load(); w > 3 {
		t.Errorf("%d at once, at most 3 may", w)
	}
	if int(env.helpers.free.Load()) != 2 {
		t.Errorf("%d of 2 helpers given back", int(env.helpers.free.Load()))
	}
	// A panic on a helper (both are free again) comes back from the wait.
	wait := env.Go(func() { time.Sleep(time.Millisecond); panic("boom") })
	func() {
		defer func() {
			v := recover()
			var p *PanicError
			if err, ok := v.(error); !ok || !errors.As(err, &p) || p.Value != "boom" {
				t.Errorf("panic came back as %v", v)
			}
		}()
		wait()
		t.Error("panic not raised by wait")
	}()
	if int(env.helpers.free.Load()) != 2 {
		t.Errorf("after the panic: %d of 2 helpers given back", int(env.helpers.free.Load()))
	}
}

// TestTryGo: TryGo runs work on a free helper and says so; with none free,
// or without helpers, it runs nothing; its panic comes back from the wait.
func TestTryGo(t *testing.T) {
	env := NewEnv(0, t.TempDir())
	if _, ok := env.TryGo(func() { t.Error("ran without helpers") }); ok {
		t.Error("ok without helpers")
	}
	env.SetHelpers(1)
	hold, started := make(chan struct{}), make(chan struct{})
	wait, ok := env.TryGo(func() { close(started); <-hold })
	if !ok {
		t.Fatal("not run with a helper free")
	}
	<-started
	if _, ok := env.TryGo(func() { t.Error("ran with no helper free") }); ok {
		t.Error("ok with no helper free")
	}
	close(hold)
	wait()
	if int(env.helpers.free.Load()) != 1 {
		t.Errorf("%d of 1 helper given back", int(env.helpers.free.Load()))
	}
	wait, ok = env.TryGo(func() { panic("boom") })
	if !ok {
		t.Fatal("not run with the helper free again")
	}
	func() {
		defer func() {
			v := recover()
			var p *PanicError
			if err, ok := v.(error); !ok || !errors.As(err, &p) || p.Value != "boom" {
				t.Errorf("panic came back as %v", v)
			}
		}()
		wait()
		t.Error("panic not raised by wait")
	}()
	if int(env.helpers.free.Load()) != 1 {
		t.Errorf("after the panic: %d of 1 helper given back", int(env.helpers.free.Load()))
	}
}

// TestParallelTakesFreedHelpers: helpers that become free while calls are
// left take some of them. Both helpers are busy when Parallel starts; its
// first call (on the caller) frees them.
func TestParallelTakesFreedHelpers(t *testing.T) {
	env := NewEnv(0, t.TempDir())
	env.SetHelpers(2)
	hold := make(chan struct{})
	w1, w2 := env.Go(func() { <-hold }), env.Go(func() { <-hold })
	var first atomic.Bool
	var busy, worst atomic.Int32
	env.Parallel(20, func(int) {
		if first.CompareAndSwap(false, true) {
			close(hold)
			w1()
			w2()
		}
		n := busy.Add(1)
		for w := worst.Load(); n > w && !worst.CompareAndSwap(w, n); w = worst.Load() {
		}
		time.Sleep(5 * time.Millisecond)
		busy.Add(-1)
	})
	if w := worst.Load(); w < 2 || w > 3 {
		t.Errorf("%d calls at once, want 2 or 3", w)
	}
	if int(env.helpers.free.Load()) != 2 {
		t.Errorf("%d of 2 helpers given back", int(env.helpers.free.Load()))
	}
}

// TestAddHelpers: helpers added while others are at work are shared like
// them, and all are given back.
func TestAddHelpers(t *testing.T) {
	env := NewEnv(0, "")
	env.AddHelpers(0)
	if env.Helpers() != 0 {
		t.Fatalf("%d helpers", env.Helpers())
	}
	env.AddHelpers(1)
	hold := make(chan struct{})
	wait, ok := env.TryGo(func() { <-hold })
	if !ok || env.Helpers() != 1 {
		t.Fatalf("ok %v, %d helpers", ok, env.Helpers())
	}
	if _, ok := env.TryGo(func() {}); ok {
		t.Fatal("ran on a helper that was busy")
	}
	env.AddHelpers(2)
	// The caller and the two added: all three calls at the same time.
	var met sync.WaitGroup
	met.Add(3)
	env.Parallel(3, func(int) { met.Done(); met.Wait() })
	close(hold)
	wait()
	if all, free := env.Helpers(), env.helpers.free.Load(); all != 3 || free != 3 {
		t.Errorf("%d helpers, %d of them free; want 3", all, free)
	}
	if none := new(Env); none.Helpers() != 0 {
		t.Error("an Env of nothing has helpers")
	} else if none.AddHelpers(2); none.Helpers() != 2 {
		t.Errorf("%d helpers, want 2", none.Helpers())
	}
}

// rowsOf makes h strips of one row, each filled with its number; at row
// fails it gives err, or panics without one.
type rowsOf struct {
	env      *Env
	h, y     int
	fails    int
	err      error
	parallel bool
}

func (s *rowsOf) Bounds() image.Rectangle { return image.Rect(0, 0, 8, s.h) }
func (s *rowsOf) ColorModel() color.Model { return color.GrayModel }
func (s *rowsOf) Env() *Env               { return s.env }
func (s *rowsOf) Close() error            { return nil }

func (s *rowsOf) Next() (image.Image, error) {
	if s.y == s.h {
		return nil, io.EOF
	}
	if s.fails > 0 && s.y == s.fails {
		if s.err != nil {
			return nil, s.err
		}
		panic("rowsOf")
	}
	g := image.NewGray(image.Rect(0, s.y, 8, s.y+1))
	fill := func(i int) { g.Pix[i] = uint8(s.y) }
	if s.parallel {
		s.env.Parallel(8, fill)
	} else {
		for i := range 8 {
			fill(i)
		}
	}
	s.y++
	return g, nil
}

// inTime fails the test when fn does not return: a deadlock.
func inTime(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("%s: stuck", what)
	}
}

// TestShareHelpers: Async stages, one after the other, that work on the
// helpers their consumer shares its work with, all of them busy or waiting,
// give every strip and give back every helper, also after an error or a
// panic and when they are closed before the end.
func TestShareHelpers(t *testing.T) {
	boom := errors.New("boom")
	for _, helpers := range []int{1, 2, 3, 7} {
		for _, c := range []struct {
			name  string
			fails int
			err   error
			stop  int
		}{{"all", 0, nil, 0}, {"error", 150, boom, 0}, {"panic", 150, nil, 0}, {"closed", 0, nil, 40}, {"closed at once", 0, nil, 1}} {
			for range 20 {
				inTime(t, fmt.Sprintf("%s with %d helpers", c.name, helpers), func() {
					env := NewEnv(0, "")
					env.ShareHelpers(helpers)
					src := Async(Async(&rowsOf{env: env, h: 200, fails: c.fails, err: c.err, parallel: true}))
					rows := 0
					var err error
					for c.stop == 0 || rows < c.stop {
						var m image.Image
						if m, err = src.Next(); err != nil {
							break
						}
						var wrong atomic.Int32
						wait := env.Go(func() { wrong.Add(0) })
						env.Parallel(8, func(i int) {
							if m.(*image.Gray).Pix[i] != uint8(rows) {
								wrong.Add(1)
							}
						})
						wait()
						if wrong.Load() != 0 {
							t.Errorf("row %d is another", rows)
						}
						rows++
					}
					src.Close()
					var p *PanicError
					switch c.name {
					case "all":
						if rows != 200 || err != io.EOF {
							t.Errorf("%d rows, %v", rows, err)
						}
					case "error":
						if rows != 150 || !errors.Is(err, boom) {
							t.Errorf("%d rows, %v", rows, err)
						}
					case "panic":
						if rows != 150 || !errors.As(err, &p) {
							t.Errorf("%d rows, %v", rows, err)
						}
					}
					if free, used := env.helpers.free.Load(), env.Budget.Used(); int(free) != helpers || used != 0 {
						t.Errorf("%s: %d of %d helpers given back, %d bytes left reserved", c.name, free, helpers, used)
					}
				})
			}
		}
	}
}

// TestShareHelpersBusy: with every helper taken for long, a stage still
// gets its strips, made on the core of the consumer that waits, and a stage
// that waits for a helper can be closed.
func TestShareHelpersBusy(t *testing.T) {
	env := NewEnv(0, "")
	env.ShareHelpers(2)
	hold := make(chan struct{})
	var waits []func()
	for range 2 {
		wait, ok := env.TryGo(func() { <-hold })
		if !ok {
			t.Fatal("no helper")
		}
		waits = append(waits, wait)
	}
	inTime(t, "all helpers busy", func() {
		src := Async(Async(&rowsOf{env: env, h: 50}))
		for y := range 30 {
			if m, err := src.Next(); err != nil || m.Bounds().Min.Y != y {
				t.Errorf("row %d: %v", y, err)
				return
			}
		}
		time.Sleep(5 * time.Millisecond) // for the stages to wait
		src.Close()
	})
	close(hold)
	for _, wait := range waits {
		wait()
	}
	if free := env.helpers.free.Load(); free != 2 {
		t.Errorf("%d of 2 helpers given back", free)
	}
}
