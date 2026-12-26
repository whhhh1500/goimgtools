package pipeline_test

import (
	"bytes"
	"io"
	"path/filepath"
	"testing"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// TestNoTempDir: where no temporary file can be made, what is beyond the
// share staged in memory stays in memory as far as the limit goes, also when
// LeaveFree asks for the room, and only more than that fails; everything
// reserved is given back.
func TestNoTempDir(t *testing.T) {
	const limit = 8 << 20
	missing := filepath.Join(t.TempDir(), "no-such-dir")
	for _, n := range []int{limit/pipeline.StagingShare + 1, limit, limit + 1} {
		fits := n <= limit
		env := pipeline.NewEnv(limit, missing)
		env.Budget.LeaveFree(limit)
		for name, open := range map[string]func(*pipeline.Env, int64) (*pipeline.Scratch, error){
			"scratch": pipeline.NewScratch, "disk scratch": pipeline.NewDiskScratch} {
			s, err := open(env, int64(n))
			if (err == nil) != fits {
				t.Fatalf("%s of %d bytes: %v", name, n, err)
			}
			if err == nil {
				if _, err := s.WriteAt([]byte{7}, int64(n)-1); err != nil || s.OnDisk() {
					t.Fatalf("%s of %d bytes: %v, on disk %v", name, n, err, s.OnDisk())
				}
				s.Close()
			}
			if u := env.Budget.Used(); u != 0 {
				t.Fatalf("%s: %d bytes still reserved", name, u)
			}
		}
		data := make([]byte, n)
		for i := range data {
			data[i] = byte(i * i >> 9)
		}
		for _, hint := range []int{0, n} {
			s := pipeline.NewSpill(env)
			if hint > 0 {
				s.Expect(int64(hint))
			}
			// What cannot fit is known before anything is written.
			_, err := s.Write(nil)
			if hint > 0 && (err == nil) != fits {
				t.Fatalf("expecting %d bytes: %v", hint, err)
			}
			for b := data; len(b) > 0 && err == nil; {
				k := min(len(b), 100_000)
				_, err = s.Write(b[:k])
				b = b[k:]
			}
			if (err == nil) != fits {
				t.Fatalf("spill of %d bytes, expecting %d: %v", n, hint, err)
			}
			if err == nil {
				got := make([]byte, n)
				if _, err := s.ReadAt(got, 0); err != nil && err != io.EOF || !bytes.Equal(got, data) {
					t.Fatalf("spill of %d bytes: read back differs, %v", n, err)
				}
			}
			s.Close()
			if u := env.Budget.Used(); u != 0 {
				t.Fatalf("spill: %d bytes still reserved", u)
			}
		}
	}
}
