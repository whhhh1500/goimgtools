package outbuf

import (
	"bytes"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// write writes n bytes to o in pieces of every size from one byte to more
// than its buffer, calling at (when given) before each, and returns them.
func write(t *testing.T, o *Buffer, n int, seed uint64, at func(written int)) []byte {
	t.Helper()
	rng := rand.New(rand.NewPCG(seed, 1))
	var want []byte
	for len(want) < n {
		k := 1 + rng.IntN(1<<rng.IntN(20))
		p := make([]byte, min(k, n-len(want)))
		for i := range p {
			p[i] = byte(rng.Uint32())
		}
		if at != nil {
			at(len(want))
		}
		if m, err := o.Write(p); m != len(p) || err != nil {
			t.Fatalf("after %d bytes, write of %d: %d, %v", len(want), len(p), m, err)
		}
		want = append(want, p...)
		clear(p) // the Buffer keeps no slice it is given
	}
	return want
}

func check(t *testing.T, o *Buffer, want []byte) {
	t.Helper()
	got, err := o.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%d bytes differ from the %d written", len(got), len(want))
	}
	if got == nil || cap(got) > len(got)+len(got)/8+64 { // a size class at most
		t.Errorf("%d bytes in a slice of %d", len(got), cap(got))
	}
}

func left(t *testing.T, dir string) int {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

// TestBuffer: what comes out is what went in, whatever its size; a file is
// made only beyond max, and is gone after Close.
func TestBuffer(t *testing.T) {
	const most = 1 << 20
	for _, n := range []int{0, 1, 70 << 10, most - 1, most, most + 1, most + fileBuf, most + fileBuf + 1, 5 << 20} {
		dir := t.TempDir()
		o := New(dir, most)
		want := write(t, o, n, uint64(n), nil)
		if got := left(t, dir) == 1; got != (n > most) {
			t.Errorf("%d bytes: a file %v", n, got)
		}
		check(t, o, want)
		o.Close()
		if left(t, dir) != 0 {
			t.Errorf("%d bytes: the file is left", n)
		}
	}
}

// TestNoFile: without a place for its file the Buffer keeps all in memory.
func TestNoFile(t *testing.T) {
	o := New(filepath.Join(t.TempDir(), "missing"), 1<<20)
	defer o.Close()
	check(t, o, write(t, o, 3<<20, 1, nil))
}

// TestFileFull: when the file takes no more (here it is made read-only
// under the Buffer), what it held and what comes after are kept in memory,
// and no other file is made.
func TestFileFull(t *testing.T) {
	for _, full := range []int{1<<20 + 1, 2 << 20, 3 << 20} {
		dir := t.TempDir()
		o := New(dir, 1<<20)
		swapped := false
		want := write(t, o, 4<<20, uint64(full), func(written int) {
			if swapped || o.f == nil || written < full {
				return
			}
			name := o.f.Name()
			o.f.Close()
			var err error
			if o.f, err = os.Open(name); err != nil {
				t.Fatal(err)
			}
			swapped = true
		})
		if !swapped || o.f != nil {
			t.Fatalf("full at %d: the file was not given up", full)
		}
		check(t, o, want)
		o.Close()
		if left(t, dir) != 0 {
			t.Errorf("full at %d: the file is left", full)
		}
	}
}

// TestFileGone: output that can be read back from nowhere is an error, not
// a wrong result.
func TestFileGone(t *testing.T) {
	dir := t.TempDir()
	o := New(dir, 1<<20)
	write(t, o, 2<<20, 5, nil)
	o.f.Close()
	if _, err := o.Bytes(); err == nil {
		t.Error("no error from a closed file")
	}
	if _, err := o.Write(make([]byte, 2*fileBuf)); err == nil {
		t.Error("no error writing to a closed file")
	}
	o.Close()
	if left(t, dir) != 0 {
		t.Error("the file is left")
	}
}
