package picstore

import (
	"bytes"
	"math/rand"
	"sync"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// A store in a file, with the window and without, holds what one in memory
// does after any reads and writes, and gives back all it reserved.
func TestStore(t *testing.T) {
	for _, limit := range []int64{64 << 20, 4 << 20, 600 << 10} {
		for seed := range int64(4) {
			rnd := rand.New(rand.NewSource(seed))
			env := pipeline.NewEnv(limit, t.TempDir())
			size := 5<<20 + rnd.Int63n(1000)
			s, err := New(env, size)
			if err != nil {
				t.Fatal(err)
			}
			if !s.sc.OnDisk() {
				t.Fatal("in memory")
			}
			if limit == 64<<20 && !s.windowed {
				t.Fatal("no window")
			}
			want := make([]byte, size)
			at := int64(0)
			for range 4000 {
				n := int64(1 + rnd.Intn(9000))
				switch rnd.Intn(50) {
				case 0:
					at = rnd.Int63n(size)
				case 1:
					at = max(0, at-rnd.Int63n(100000))
				case 2:
					n = 1 + rnd.Int63n(200000)
				}
				if at+n > size {
					at = max(0, size-n)
					n = size - at
				}
				if rnd.Intn(3) == 0 {
					p := want[at : at+n]
					rnd.Read(p)
					if _, err := s.WriteAt(p, at); err != nil {
						t.Fatal(err)
					}
				} else {
					got := make([]byte, n)
					if _, err := s.ReadAt(got, at); err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, want[at:at+n]) {
						t.Fatalf("limit %d, seed %d: %d bytes at %d differ", limit, seed, n, at)
					}
				}
				if rnd.Intn(4) != 0 {
					at += n
				}
			}
			for _, off := range []int64{-1, size - 9, size} {
				if _, err := s.ReadAt(make([]byte, 10), off); err == nil {
					t.Errorf("read at %d", off)
				}
				if _, err := s.WriteAt(make([]byte, 10), off); err == nil {
					t.Errorf("written at %d", off)
				}
			}
			var wg sync.WaitGroup
			for g := range 4 {
				wg.Add(1)
				go func() {
					defer wg.Done()
					rnd := rand.New(rand.NewSource(int64(g)))
					got := make([]byte, 3000)
					for range 500 {
						off := rnd.Int63n(size - 3000)
						if _, err := s.ReadAt(got, off); err != nil || !bytes.Equal(got, want[off:off+3000]) {
							t.Errorf("read at %d with others: %v", off, err)
							return
						}
					}
				}()
			}
			wg.Wait()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			if u := env.Budget.Used(); u != 0 {
				t.Fatalf("%d bytes still reserved", u)
			}
		}
	}
}
