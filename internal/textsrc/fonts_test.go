package textsrc

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func noLimit(int64) error { return nil }

// TestUsualAsDefaults: the fonts opened as text needs them, from the list
// of files there, are the ones Defaults lists, so that each character is
// drawn in the same font.
func TestUsualAsDefaults(t *testing.T) {
	a, err := Load(nil, nil, noLimit)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(nil)
	b := &Set{reserve: noLimit, pending: Defaults(), opened: true}
	defer b.Close(nil)
	if err := b.more(); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"A", "中", "é", "Ω", "я", "ש", "س", "ไ", "अ", "한", "あ", "☃", "😀", "∑", "𓀀", "\U000F1234"} {
		rs := []rune(s)
		fa, err := a.PickFor(rs, 0)
		if err != nil {
			t.Fatal(err)
		}
		fb, err := b.PickFor(rs, 0)
		if err != nil {
			t.Fatal(err)
		}
		if fa.Info != fb.Info {
			t.Errorf("%q is drawn in %+v, by Defaults in %+v", s, fa.Info, fb.Info)
		}
	}
	// With every font opened, the two lists are one.
	fa, fb := a.Fonts(), b.Fonts()
	if len(fa) != len(Defaults()) {
		t.Errorf("%d fonts opened, Defaults lists %d", len(fa), len(Defaults()))
	}
	for i := range min(len(fa), len(fb)) {
		if fa[i] != fb[i] {
			t.Errorf("font %d: %+v, by Defaults %+v", i, fa[i], fb[i])
		}
	}
}

// TestUsualNoFont: files at the usual places that hold no font are passed
// over, and when none of the Chinese-capable ones does, the fonts are
// those of Defaults; so they are when none of the files is there.
func TestUsualNoFont(t *testing.T) {
	dir := t.TempDir()
	bad, good := filepath.Join(dir, "bad.ttf"), filepath.Join(dir, "good.ttf")
	if err := os.WriteFile(bad, []byte("not a font at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(good, goregular.TTF, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		known []string
		want  string // the first font's file; "" for that of Defaults
	}{
		{"the second", []string{bad, filepath.Join(dir, "none.ttf"), good}, good},
		{"not one", []string{bad, dir}, ""},
		{"none there", []string{filepath.Join(dir, "none.ttf")}, ""},
	} {
		s := &Set{reserve: noLimit, pending: present(c.known, []string{bad})}
		if err := s.more(); err != nil {
			t.Fatal(err)
		}
		if len(s.fonts) != 1 {
			t.Fatalf("%s: %d fonts", c.name, len(s.fonts))
		}
		want := c.want
		if want == "" {
			want = Defaults()[0].Path
		}
		if got := s.fonts[0].Info.Path; got != want {
			t.Errorf("%s: the first font is %q, want %q", c.name, got, want)
		}
		// All of them: a character no font has.
		if _, err := s.Pick(0xF1234); err != nil {
			t.Fatal(err)
		}
		builtIns := 0
		for _, f := range s.Fonts() {
			if f.Path == "" {
				builtIns++
			}
		}
		if builtIns != 1 {
			t.Errorf("%s: the built-in font is there %d times: %+v", c.name, builtIns, s.Fonts())
		}
		s.Close(nil)
	}
}

// TestCollectionFont: of a collection only the font asked for is read: one
// that is broken spoils no other, and System's way of reading every font
// still finds how many there are.
func TestCollectionFont(t *testing.T) {
	// A collection of Go Regular three times, the last one broken.
	const head = 12 + 3*4
	ttf := append([]byte(nil), goregular.TTF...)
	for i := range int(binary.BigEndian.Uint16(ttf[4:])) {
		rec := ttf[12+16*i:]
		binary.BigEndian.PutUint32(rec[8:], binary.BigEndian.Uint32(rec[8:])+head)
	}
	ttc := append([]byte("ttcf\x00\x01\x00\x00"), make([]byte, head-8)...)
	binary.BigEndian.PutUint32(ttc[8:], 3)
	for i, at := range []uint32{head, head, head + 4} {
		binary.BigEndian.PutUint32(ttc[12+4*i:], at)
	}
	path := filepath.Join(t.TempDir(), "three.ttc")
	if err := os.WriteFile(path, append(ttc, ttf...), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		f, err := openFile(path, i)
		if err != nil {
			t.Fatalf("font %d: %v", i, err)
		}
		if f.Info.Full != "Go Regular" || f.Info.Index != i || !f.Has('A') {
			t.Errorf("font %d: %+v", i, f.Info)
		}
		f.Close()
	}
	for i, want := range map[int]string{2: "is not a font file", 3: "holds 3 fonts, there is no #3", -1: "holds 3 fonts, there is no #-1"} {
		if _, err := openFile(path, i); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("font %d: %v, want %q", i, err, want)
		}
	}
}
