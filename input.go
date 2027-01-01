package goimgtools

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"io/fs"
	"os"

	"github.com/whhhh1500/goimgtools/pipeline"
)

// input is an opened image file: always readable front to back, and
// readable at any offset either directly (a file, a byte slice) or after
// being copied into a spill buffer (a plain io.Reader).
type input struct {
	closer io.Closer
	br     *bufio.Reader
	ra     io.ReaderAt
	size   int64
	spill  *pipeline.Spill
	env    *pipeline.Env // the run's, when spill is set
	// at, when set, is asked for random access instead (the Input of a
	// Codec that calls a decoder of this package).
	at func() (io.ReaderAt, int64, error)
	// gen makes the pixels of an input that is not a file (Text,
	// FromImage, FromSource); kind names it in Info.Format.
	gen  func(env *pipeline.Env) (pipeline.Source, error)
	kind string
	// ioErr is the first error (other than the end of the data) that
	// reading the input itself gave. When it is set, whatever the decoder
	// says afterwards is the fault of the reading, not of the image.
	ioErr error
	// raw is the reader of a plain-reader input, which br reads through,
	// and read how many bytes have come from it. While recording, rec holds
	// them all (see record).
	raw       *swapReader
	read      int64
	rec       []byte
	recording bool
}

// recordMax is the most a decoder may read of a plain reader while the
// input is recorded: the headers of a JPEG, with the metadata before them.
const recordMax = 1 << 20

// tracked passes reads through and remembers the first that failed.
type tracked struct {
	r  io.Reader
	in *input
}

func (t tracked) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if err != nil && err != io.EOF && t.in.ioErr == nil {
		t.in.ioErr = err
	}
	t.in.read += int64(n)
	if t.in.recording {
		if len(t.in.rec)+n > recordMax {
			t.in.stopRecording()
		} else {
			t.in.rec = append(t.in.rec, p[:n]...)
		}
	}
	return n, err
}

// record starts keeping everything read from a plain reader, of which
// nothing has been taken yet, so that random access to the whole input can
// still be had once a decoder has read its headers front to back (recorded).
// It reports whether it does: not for an input that has random access of its
// own, nor after recordMax bytes.
func (in *input) record() bool {
	if in.raw == nil || in.ra != nil || in.at != nil || in.read != int64(in.br.Buffered()) {
		return false
	}
	held, _ := in.br.Peek(in.br.Buffered())
	in.rec = append(make([]byte, 0, max(len(held), 4<<10)), held...)
	in.recording = true
	return true
}

// stopRecording drops what record kept.
func (in *input) stopRecording() { in.rec, in.recording = nil, false }

// recorded returns random access to the whole of an input that record has
// kept from its start: what was read so far and the rest of the reader,
// copied to a spill buffer (a temporary file when it does not fit in the
// memory budget). The input is not to be read front to back after it.
func (in *input) recorded(env *pipeline.Env) (io.ReaderAt, int64, error) {
	if !in.recording {
		return nil, 0, errors.New("goimgtools: the start of the input was not kept")
	}
	head := in.rec
	in.stopRecording()
	in.spill, in.env = pipeline.NewSpill(env), env
	_, err := in.spill.Write(head)
	if err == nil {
		_, err = io.Copy(in.spill, tracked{in.raw.r, in})
	}
	if err != nil {
		in.raw.r = failed{err}
		return nil, 0, err
	}
	// What is still read front to back (a decoder that finds it cannot use
	// the random access after all) goes on where it was, from the copy.
	size := in.spill.Size()
	in.raw.r = io.NewSectionReader(in.spill, int64(len(head)), size-int64(len(head)))
	in.ra, in.size = in.spill, size
	return in.ra, in.size, nil
}

// swapReader reads from r, which can be put in place of another.
type swapReader struct{ r io.Reader }

func (s *swapReader) Read(p []byte) (int, error) { return s.r.Read(p) }

// failed is a reader that has failed.
type failed struct{ err error }

func (f failed) Read([]byte) (int, error) { return 0, f.err }

type trackedAt struct {
	r  io.ReaderAt
	in *input
}

func (t trackedAt) ReadAt(p []byte, off int64) (int, error) {
	n, err := t.r.ReadAt(p, off)
	if err != nil && err != io.EOF && t.in.ioErr == nil {
		t.in.ioErr = err
	}
	return n, err
}

// classify sorts an error that came out of recognising or decoding the
// input: it is the input's fault (ErrFormat) unless something else is to
// blame, namely the reading itself, the memory limit, or the working
// storage (a temporary file).
func (in *input) classify(err error) error {
	if e := in.env.Err(); e != nil && err != nil && err != io.EOF {
		return e // cancelled: a decoder may not say why reading the spill failed
	}
	if err == nil || err == io.EOF || in.gen != nil || errors.Is(err, ErrFormat) || errors.Is(err, pipeline.ErrMemoryLimit) {
		return err
	}
	if in.ioErr != nil {
		if errors.Is(err, in.ioErr) {
			return err
		}
		return fmt.Errorf("goimgtools: reading the input: %w", in.ioErr)
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err // the run's own (pipeline.Env.Err), from the working storage
	}
	return fmt.Errorf("%w: %w", ErrFormat, err)
}

// decoded is a decoder's Source with its errors sorted by classify.
type decoded struct {
	pipeline.Source
	in *input
}

func (d *decoded) Next() (image.Image, error) {
	m, err := d.Source.Next()
	if err != nil && err != io.EOF {
		return nil, d.in.classify(err)
	}
	return m, err
}

func (d *decoded) Env() *pipeline.Env  { return pipeline.EnvOf(d.Source) }
func (d *decoded) Opaque() bool        { return pipeline.IsOpaque(d.Source) }
func (d *decoded) Meta() pipeline.Meta { return pipeline.MetaOf(d.Source) }

// Subsampling passes on what a JPEG decoder says about its strips (see
// shrinkFactor); ok is false for every other decoder.
func (d *decoded) Subsampling() (ratio image.YCbCrSubsampleRatio, gray, ok bool) {
	if j, is := d.Source.(interface {
		Subsampling() (image.YCbCrSubsampleRatio, bool, bool)
	}); is {
		return j.Subsampling()
	}
	return 0, false, false
}

// KeepYCbCr passes on to a JPEG decoder that its YCbCr strips are to be
// handed out as they are, not converted to RGB.
func (d *decoded) KeepYCbCr() {
	if j, is := d.Source.(interface{ KeepYCbCr() }); is {
		j.KeepYCbCr()
	}
}

// ConvertRows passes on to a JPEG decoder that only these rows are wanted
// in RGB (see jpegstream's ConvertRows); false where it cannot.
func (d *decoded) ConvertRows(y0, y1 int) bool {
	j, is := d.Source.(interface{ ConvertRows(y0, y1 int) bool })
	return is && j.ConvertRows(y0, y1)
}

// ShrinkOnLoad passes on a request to a JPEG decoder to decode the image
// reduced by k; false where the decoder cannot.
func (d *decoded) ShrinkOnLoad(k int) bool {
	j, is := d.Source.(interface{ ShrinkOnLoad(k int) bool })
	return is && j.ShrinkOnLoad(k)
}

// ShrinkOnLoadLibjpeg is ShrinkOnLoad as libjpeg does it (for
// MethodLibvips).
func (d *decoded) ShrinkOnLoadLibjpeg(k int) bool {
	j, is := d.Source.(interface{ ShrinkOnLoadLibjpeg(k int) bool })
	return is && j.ShrinkOnLoadLibjpeg(k)
}

// ScaleOnLoad passes on a request to a WebP decoder to decode the image
// scaled to w x h as libwebp does; false where the decoder cannot.
// UseLevel forwards the TIFF decoder's (see tiffstream).
func (d *decoded) UseLevel(w, h int) bool {
	j, is := d.Source.(interface{ UseLevel(w, h int) bool })
	return is && j.UseLevel(w, h)
}

func (d *decoded) ScaleOnLoad(w, h int) bool {
	j, is := d.Source.(interface{ ScaleOnLoad(w, h int) bool })
	return is && j.ScaleOnLoad(w, h)
}

func fileInput(path string) (*input, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	in := &input{closer: f, size: st.Size()}
	in.br, in.ra = bufio.NewReaderSize(tracked{f, in}, bufferFor(st.Size())), trackedAt{f, in}
	return in, nil
}

func bytesInput(data []byte) *input {
	r := bytes.NewReader(data)
	return &input{br: bufio.NewReaderSize(r, bufferFor(int64(len(data)))), ra: r, size: int64(len(data))}
}

// bufferFor is the size of the buffer an input of size bytes is read
// through: 64KB, or less for a file that does not fill them. (A size of 0
// says nothing: a device.)
func bufferFor(size int64) int {
	if size <= 0 {
		return 64 << 10
	}
	return int(min(max(size+1, 4<<10), 64<<10))
}

func readerInput(r io.Reader) *input {
	in := &input{raw: &swapReader{r}}
	in.br = bufio.NewReaderSize(tracked{in.raw, in}, 64<<10)
	return in
}

// again is the input once more, to be read front to back from its start
// again while in is still open: for an input with random access (a file, a
// byte slice, a reader that has been copied to working storage), else nil.
// It shares in's data and is not to be closed instead of it.
func (in *input) again() *input {
	if in.ra == nil || in.gen != nil || in.size <= 0 {
		return nil // no random access, or a size that says nothing (a device)
	}
	n := &input{ra: in.ra, size: in.size, env: in.env, kind: in.kind}
	n.br = bufio.NewReaderSize(tracked{io.NewSectionReader(in.ra, 0, in.size), n}, bufferFor(in.size))
	return n
}

// readerAt returns random access to the whole input. A plain reader is
// first copied to a spill buffer, which is a temporary file when the data
// does not fit in the memory budget.
func (in *input) readerAt(env *pipeline.Env) (io.ReaderAt, int64, error) {
	return in.readerAtAfter(env, nil)
}

// readerAtAfter is readerAt for an input of which head has already been
// read front to back.
func (in *input) readerAtAfter(env *pipeline.Env, head []byte) (io.ReaderAt, int64, error) {
	if in.ra != nil {
		return in.ra, in.size, nil
	}
	if in.at != nil {
		ra, size, err := in.at()
		if err != nil {
			return nil, 0, err
		}
		in.ra, in.size = ra, size
		return ra, size, nil
	}
	in.spill, in.env = pipeline.NewSpill(env), env
	if _, err := in.spill.Write(head); err != nil {
		return nil, 0, err
	}
	if _, err := io.Copy(in.spill, in.br); err != nil {
		return nil, 0, err
	}
	in.ra, in.size = in.spill, in.spill.Size()
	return in.ra, in.size, nil
}

// rewind gives random access to the input (as readerAt) and starts its
// front-to-back reading over from the beginning, for an input of which
// nothing has been read front to back but what was peeked at.
func (in *input) rewind(env *pipeline.Env) (io.ReaderAt, int64, error) {
	ra, size, err := in.readerAt(env)
	if err != nil {
		return nil, 0, err
	}
	in.br = bufio.NewReaderSize(io.NewSectionReader(ra, 0, size), 64<<10)
	return ra, size, nil
}

func (in *input) Close() error {
	if in.spill != nil {
		in.spill.Close()
		in.spill = nil
	}
	if in.closer != nil {
		return in.closer.Close()
	}
	return nil
}

// generated is the "format" of an input that is made, not read.
const generated = "generated"

// decoder opens the decoder of a recognised format, or makes the pixels of
// an input that is not read from anywhere.
func (in *input) decoder(format string, env *pipeline.Env) (pipeline.Source, error) {
	if format == generated {
		return in.gen(env)
	}
	f := formatNamed(format)
	if f == nil {
		return nil, fmt.Errorf("goimgtools: %s input is not supported", format)
	}
	return f.open(in, env)
}
