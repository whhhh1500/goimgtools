package pipeline

import (
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// helperSet counts the helpers of a pipeline: all of them, and the free ones.
type helperSet struct {
	all, free atomic.Int32
	// With shared, the goroutines of Async work on helpers too, taking one
	// for each strip.
	shared  bool
	waiting atomic.Int32
	mu      sync.Mutex
	wake    sync.Cond
}

// acquire waits for a helper to make a strip with. It is not needed while
// the stage that wants the strip waits for it (hungry): then its core is
// free for that. ok is false when the stage was closed.
func (h *helperSet) acquire(hungry, closed *atomic.Bool) (own, ok bool) {
	if closed.Load() {
		return false, false
	}
	if hungry.Load() {
		return false, true
	}
	if h.take() {
		return true, true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.waiting.Add(1)
	defer h.waiting.Add(-1)
	for {
		if closed.Load() {
			return false, false
		}
		if hungry.Load() {
			return false, true
		}
		if h.take() {
			return true, true
		}
		h.wake.Wait()
	}
}

// signal wakes those that wait in acquire.
func (h *helperSet) signal() {
	if h.waiting.Load() > 0 {
		h.mu.Lock()
		h.wake.Broadcast()
		h.mu.Unlock()
	}
}

// ShareHelpers is SetHelpers for a pipeline whose Async stages work on the
// helpers as well, instead of on cores of their own: each takes one for as
// long as it makes a strip, or works on the core of the stage that waits for
// the strip. A stage that waits then leaves its core to the others. Call it
// before the stages are made; n goroutines and that of the last stage are
// busy at a time.
func (e *Env) ShareHelpers(n int) {
	e.SetHelpers(n)
	h := e.helpers
	h.shared, h.wake.L = true, &h.mu
}

// take takes a free helper, if there is one.
func (h *helperSet) take() bool {
	for n := h.free.Load(); n > 0; n = h.free.Load() {
		if h.free.CompareAndSwap(n, n-1) {
			return true
		}
	}
	return false
}

// give gives a helper back, or adds one.
func (h *helperSet) give() { h.free.Add(1); h.signal() }

// SetHelpers lets the stages of the pipeline share their work with up to
// n goroutines besides their own (see Parallel); 0, the default, keeps all
// the work of a stage on the goroutine that pulls its strips. It is a
// limit for the whole pipeline: however many stages share work, no more
// than n helpers are busy at a time. Call it before the pipeline is
// built, since stages that share work set themselves up for it then.
func (e *Env) SetHelpers(n int) {
	e.helpers = new(helperSet)
	e.AddHelpers(n)
}

// AddHelpers adds n helpers while the pipeline runs: the cores of stages
// that have done their work, for those that still have some (an encoder that
// goes on once the last strip is read). Helpers then says more than it did
// when the pipeline was built, so that a stage which sizes its buffers by it
// asks once.
func (e *Env) AddHelpers(n int) {
	if n <= 0 {
		return
	}
	if e.helpers == nil {
		e.helpers = new(helperSet)
	}
	e.helpers.all.Add(int32(n))
	e.helpers.free.Add(int32(n))
}

// Helpers is how many helpers there are, busy or free: what SetHelpers was
// given and AddHelpers added.
func (e *Env) Helpers() int {
	if e == nil || e.helpers == nil {
		return 0
	}
	return int(e.helpers.all.Load())
}

// Parallel calls fn(0), fn(1), …, fn(n-1), each once, and returns when all
// of them have returned. They run at the same time on the calling
// goroutine and on as many helpers as are free at that moment (see
// SetHelpers), and on helpers that become free while calls are left (the
// calling goroutine looks for them between its calls); without helpers
// they run one after another, in order, on the calling goroutine. So the
// calls must not depend on each other, and what they write must not
// overlap.
//
// A helper is taken only for as long as the calls run and never waits for
// anything, so Parallel cannot block on other stages, and it may be used
// inside a call of Parallel. A panic in any call is raised again on the
// calling goroutine, as a *PanicError, once all have returned.
func (e *Env) Parallel(n int, fn func(i int)) {
	if n <= 0 {
		return
	}
	if n == 1 || e.Helpers() == 0 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	helpers := e.helpers
	var (
		next   atomic.Int64
		failed atomic.Pointer[PanicError]
		wg     sync.WaitGroup
		taken  int // helpers taken, by the calling goroutine only
	)
	var work func(caller bool)
	// take takes a free helper, if there is one and calls are left for it.
	take := func() bool {
		if taken >= n-1 || next.Load() >= int64(n)-1 {
			return false
		}
		if !helpers.take() {
			return false
		}
		taken++
		wg.Add(1)
		go func() {
			defer func() { helpers.give(); wg.Done() }()
			work(false)
		}()
		return true
	}
	work = func(caller bool) {
		defer func() {
			if v := recover(); v != nil {
				p, ok := v.(*PanicError)
				if !ok {
					p = &PanicError{Value: v, Stack: debug.Stack()}
				}
				failed.CompareAndSwap(nil, p)
			}
		}()
		for {
			i := next.Add(1) - 1
			if i >= int64(n) || failed.Load() != nil {
				return
			}
			fn(int(i))
			if caller {
				for take() {
				}
			}
		}
	}
	for take() {
	}
	work(true)
	wg.Wait()
	if p := failed.Load(); p != nil {
		panic(p)
	}
}

// Go runs fn on a helper of the pipeline that is free, and returns a
// function that waits for fn to end. With no helper free it runs fn at
// once, on the calling goroutine, and returns a function that does
// nothing; so Go never waits for a helper, and the pipeline stays within
// the helpers it was given. A panic of fn on a helper is raised again by
// the wait function, as a *PanicError. The wait function must be called
// exactly once, before what fn uses is reused.
//
// It is for work a stage can go on without, such as compressing one block
// while the next is being filled; Parallel is for work it waits for.
func (e *Env) Go(fn func()) (wait func()) {
	if wait, ok := e.TryGo(fn); ok {
		return wait
	}
	fn()
	return func() {}
}

// TryGo is Go that never runs fn on the calling goroutine: with a helper
// free it runs fn on it and returns a function that waits for fn to end,
// and true; with none free it does not run fn, and returns false. It is
// for work a stage can put off until a helper is free while it goes on
// with its own, such as compressing a block it has filled while it fills
// the next.
func (e *Env) TryGo(fn func()) (wait func(), ok bool) {
	if e.Helpers() == 0 {
		return nil, false
	}
	helpers := e.helpers
	if !helpers.take() {
		return nil, false
	}
	var failed *PanicError
	done := make(chan struct{})
	go func() {
		defer func() {
			if v := recover(); v != nil {
				p, ok := v.(*PanicError)
				if !ok {
					p = &PanicError{Value: v, Stack: debug.Stack()}
				}
				failed = p
			}
			helpers.give()
			close(done)
		}()
		fn()
	}()
	return func() {
		<-done
		if failed != nil {
			panic(failed)
		}
	}, true
}
