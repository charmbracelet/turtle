package output

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Writer buffers an output of a utility the way stdio does: by blocks, or
// by lines when it's the standard output on a terminal. Utilities must call
// Flush, Finish or Close before returning. A write error may surface from any
// later call, Flush included, and is always a [*WriteError].
type Writer struct {
	buf   *bufio.Writer
	lines bool
	sep   byte
	c     io.Closer
	rt    *coreutils.Runtime
	prog  string
}

// WriteError is a failure to write to the output of a [Writer].
type WriteError struct {
	Err error
}

// Error implements the error interface.
func (e *WriteError) Error() string {
	return e.Err.Error()
}

// Unwrap returns the underlying error.
func (e *WriteError) Unwrap() error {
	return e.Err
}

// Stdout returns a Writer buffering the standard output of rt, for the
// utility prog.
func Stdout(rt *coreutils.Runtime, prog string) *Writer {
	return &Writer{buf: bufio.NewWriterSize(rt.Stdout, bufSize), lines: rt.Terminal(1), sep: '\n', rt: rt, prog: prog}
}

// Open returns a Writer buffering f, an output file of the utility prog,
// which Close closes.
func Open(rt *coreutils.Runtime, prog string, f io.WriteCloser) *Writer {
	return &Writer{buf: bufio.NewWriterSize(f, bufSize), c: f, rt: rt, prog: prog}
}

const bufSize = 32 * 1024

// LineBuffered makes w flush after every record ending with sep, as on a
// terminal with '\n'.
func (w *Writer) LineBuffered(sep byte) {
	w.lines, w.sep = true, sep
}

// Write implements io.Writer.
func (w *Writer) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if err == nil && w.lines && bytes.IndexByte(p, w.sep) >= 0 {
		err = w.buf.Flush()
	}
	return n, wrap(err)
}

// WriteString implements io.StringWriter.
func (w *Writer) WriteString(s string) (int, error) {
	n, err := w.buf.WriteString(s)
	if err == nil && w.lines && strings.IndexByte(s, w.sep) >= 0 {
		err = w.buf.Flush()
	}
	return n, wrap(err)
}

// WriteByte implements io.ByteWriter.
func (w *Writer) WriteByte(c byte) error {
	err := w.buf.WriteByte(c)
	if err == nil && w.lines && c == w.sep {
		err = w.buf.Flush()
	}
	return wrap(err)
}

// Flush writes any buffered data to the output.
func (w *Writer) Flush() error {
	return wrap(w.buf.Flush())
}

// Close flushes w, then closes the file it was opened on, if any. A failed
// flush is returned as a [*WriteError], joined with the error of the close.
func (w *Writer) Close() error {
	err := w.Flush()
	if w.c != nil {
		err = errors.Join(err, w.c.Close())
		w.c = nil
	}
	return err
}

// Errorf flushes w, so the diagnostic comes after what was written before
// it, then writes the diagnostic as [stdopts.Errorf] does. A failed flush
// is left for Finish to report, as the error is sticky.
func (w *Writer) Errorf(format string, args ...any) {
	_ = w.Flush()
	stdopts.Errorf(w.rt, w.prog, format, args...)
}

// Err returns the sticky write error recorded by w, if any, as a [*WriteError].
func (w *Writer) Err() error {
	_, err := w.buf.Write(nil)
	return wrap(err)
}

// Finish flushes w at the end of a run which returned err. A write error,
// from the run or the flush, is reported as "prog: write error: ..." and
// turned into an exit error with code, except for a broken pipe which prints
// nothing and exits with [stdopts.SigpipeStatus]; any other error is returned
// as is. A context error of the run is always returned as is.
func (w *Writer) Finish(code int, err error) error {
	ferr := w.Flush()
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if ferr != nil && !errors.As(err, new(*WriteError)) {
		err = ferr
	}
	if writeErr, ok := errors.AsType[*WriteError](err); ok {
		return stdopts.ReportWriteError(w.rt, w.prog, code, writeErr.Err)
	}
	return err
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	return &WriteError{Err: err}
}

var (
	_ io.Writer       = (*Writer)(nil)
	_ io.StringWriter = (*Writer)(nil)
	_ io.ByteWriter   = (*Writer)(nil)
)
