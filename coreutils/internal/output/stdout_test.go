package output

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"testing"

	"charm.land/turtle/coreutils"
)

type countingWriter struct {
	bytes.Buffer
	writes int
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(p)
}

type write struct {
	data string
	via  string
}

func TestStdout(t *testing.T) {
	big := strings.Repeat("x", 40*1024)
	tests := []struct {
		name       string
		terminal   bool
		lineBuf    bool
		sep        byte
		writes     []write
		wantWrites int
	}{
		{
			name:       "buffers until flushed",
			writes:     []write{{"a\n", "string"}, {"b\n", "bytes"}, {"c", "byte"}},
			wantWrites: 1,
		},
		{
			name:       "flushes each line on a terminal",
			terminal:   true,
			writes:     []write{{"a\n", "string"}, {"b", "bytes"}, {"c\n", "bytes"}, {"d", "byte"}, {"\n", "byte"}},
			wantWrites: 3,
		},
		{
			name:       "flushes each line when line buffered",
			lineBuf:    true,
			sep:        '\n',
			writes:     []write{{"a\n", "string"}, {"b", "bytes"}, {"\n", "byte"}},
			wantWrites: 2,
		},
		{
			name:       "flushes each record when line buffered on another separator",
			lineBuf:    true,
			sep:        0,
			writes:     []write{{"a\x00", "string"}, {"b\n", "bytes"}, {"c\x00", "bytes"}, {"d", "byte"}, {"\x00", "byte"}},
			wantWrites: 3,
		},
		{
			name:       "writes larger than the buffer go through",
			writes:     []write{{"a", "string"}, {big, "bytes"}},
			wantWrites: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out countingWriter
			rt := &coreutils.Runtime{Stdout: &out, IsTerminal: func(int) bool { return tt.terminal }}
			w := Stdout(rt, "prog")
			if tt.lineBuf {
				w.LineBuffered(tt.sep)
			}
			var want strings.Builder
			for _, wr := range tt.writes {
				var err error
				switch wr.via {
				case "string":
					_, err = w.WriteString(wr.data)
				case "bytes":
					_, err = w.Write([]byte(wr.data))
				case "byte":
					err = w.WriteByte(wr.data[0])
				}
				if err != nil {
					t.Fatalf("write error = %v", err)
				}
				want.WriteString(wr.data)
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("Flush error = %v", err)
			}
			if out.String() != want.String() {
				t.Errorf("output = %q, want %q", out.String(), want.String())
			}
			if out.writes != tt.wantWrites {
				t.Errorf("writes = %d, want %d", out.writes, tt.wantWrites)
			}
		})
	}

	t.Run("reports write errors on flush", func(t *testing.T) {
		want := errors.New("disk full")
		w := Stdout(&coreutils.Runtime{Stdout: errWriter{want}}, "prog")
		if _, err := w.WriteString("x"); err != nil {
			t.Fatalf("WriteString error = %v", err)
		}
		err := w.Flush()
		if !errors.Is(err, want) {
			t.Errorf("Flush error = %v, want %v", err, want)
		}
		if _, ok := errors.AsType[*WriteError](err); !ok {
			t.Errorf("Flush error = %T, want *WriteError", err)
		}
	})

	t.Run("reports write errors on a terminal line", func(t *testing.T) {
		want := errors.New("broken pipe")
		w := Stdout(&coreutils.Runtime{Stdout: errWriter{want}, IsTerminal: func(int) bool { return true }}, "prog")
		_, err := w.WriteString("x\n")
		if !errors.Is(err, want) {
			t.Errorf("WriteString error = %v, want %v", err, want)
		}
		if _, ok := errors.AsType[*WriteError](err); !ok {
			t.Errorf("WriteString error = %T, want *WriteError", err)
		}
	})
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

func TestErrorf(t *testing.T) {
	broken := errors.New("broken pipe")
	tests := []struct {
		name       string
		stdout     io.Writer
		wantStdout string
		wantStderr string
		wantFinish error
	}{
		{
			name:       "flushes before the diagnostic",
			stdout:     &bytes.Buffer{},
			wantStdout: "out\n",
			wantStderr: "prog: no such file\n",
		},
		{
			name:       "a failed flush is reported by Finish",
			stdout:     errWriter{broken},
			wantStderr: "prog: no such file\nprog: write error: broken pipe\n",
			wantFinish: broken,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			w := Stdout(&coreutils.Runtime{Stdout: tt.stdout, Stderr: &stderr}, "prog")
			if _, err := w.WriteString("out\n"); err != nil {
				t.Fatalf("WriteString error = %v", err)
			}
			w.Errorf("no such %s", "file")
			if buf, ok := tt.stdout.(*bytes.Buffer); ok && buf.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", buf.String(), tt.wantStdout)
			}
			if err := w.Finish(1, nil); !errors.Is(err, tt.wantFinish) {
				t.Errorf("Finish error = %v, want %v", err, tt.wantFinish)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestFinish(t *testing.T) {
	broken := errors.New("broken pipe")
	other := errors.New("other")
	tests := []struct {
		name       string
		stdout     io.Writer
		err        error
		wantErr    error
		wantCode   int
		wantStderr string
	}{
		{
			name:   "success flushes",
			stdout: &bytes.Buffer{},
		},
		{
			name:    "other errors pass through",
			stdout:  &bytes.Buffer{},
			err:     other,
			wantErr: other,
		},
		{
			name:       "a failed flush is a write error",
			stdout:     errWriter{broken},
			wantErr:    broken,
			wantCode:   2,
			wantStderr: "prog: write error: broken pipe\n",
		},
		{
			name:       "a failed flush wins over another error",
			stdout:     errWriter{broken},
			err:        &coreutils.ExitError{Code: 1},
			wantErr:    broken,
			wantCode:   2,
			wantStderr: "prog: write error: broken pipe\n",
		},
		{
			name:    "a context error is kept over a failed flush",
			stdout:  errWriter{broken},
			err:     context.Canceled,
			wantErr: context.Canceled,
		},
		{
			name:    "a wrapped context error is kept over a failed flush",
			stdout:  errWriter{broken},
			err:     fmt.Errorf("reading: %w", context.DeadlineExceeded),
			wantErr: context.DeadlineExceeded,
		},
		{
			name:    "a context error is kept over a write error",
			stdout:  &bytes.Buffer{},
			err:     &WriteError{Err: context.Canceled},
			wantErr: context.Canceled,
		},
		{
			name:       "the run's write error is kept",
			stdout:     errWriter{broken},
			err:        &WriteError{Err: other},
			wantErr:    other,
			wantCode:   2,
			wantStderr: "prog: write error: other\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			w := Stdout(&coreutils.Runtime{Stdout: tt.stdout, Stderr: &stderr}, "prog")
			if _, err := w.WriteString("x"); err != nil {
				t.Fatalf("WriteString error = %v", err)
			}
			err := w.Finish(2, tt.err)
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Finish error = %v, want %v", err, tt.wantErr)
			}
			exitErr, ok := errors.AsType[*coreutils.ExitError](err)
			if tt.wantCode != 0 && (!ok || exitErr.Code != tt.wantCode) {
				t.Errorf("Finish error = %v, want exit code %d", err, tt.wantCode)
			}
			if tt.wantCode == 0 && ok {
				t.Errorf("Finish error = %v, want no exit error", err)
			}
			if buf, ok := tt.stdout.(*bytes.Buffer); ok && buf.String() != "x" {
				t.Errorf("output = %q, want it flushed", buf.String())
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

type file struct {
	io.Writer
	closeErr error
	closed   int
}

func (f *file) Close() error {
	f.closed++
	return f.closeErr
}

func TestOpen(t *testing.T) {
	broken := errors.New("disk full")
	closeErr := errors.New("close failed")
	tests := []struct {
		name      string
		w         io.Writer
		closeErr  error
		wantOut   string
		wantErrs  []error
		wantWrite bool // the error is a *WriteError
	}{
		{
			name:    "flushes and closes",
			w:       &bytes.Buffer{},
			wantOut: "a\nb\n",
		},
		{
			name:      "a failed flush is a write error",
			w:         errWriter{broken},
			wantErrs:  []error{broken},
			wantWrite: true,
		},
		{
			name:      "a failed flush is joined with a failed close",
			w:         errWriter{broken},
			closeErr:  closeErr,
			wantErrs:  []error{broken, closeErr},
			wantWrite: true,
		},
		{
			name:     "a failed close is returned as is",
			w:        &bytes.Buffer{},
			closeErr: closeErr,
			wantOut:  "a\nb\n",
			wantErrs: []error{closeErr},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &file{Writer: tt.w, closeErr: tt.closeErr}
			rt := &coreutils.Runtime{IsTerminal: func(int) bool { return true }}
			w := Open(rt, "prog", f)
			if _, err := w.WriteString("a\nb\n"); err != nil {
				t.Fatalf("WriteString error = %v", err)
			}
			if buf, ok := tt.w.(*bytes.Buffer); ok && buf.Len() != 0 {
				t.Errorf("output before Close = %q, want it buffered", buf.String())
			}
			err := w.Close()
			if (err == nil) != (len(tt.wantErrs) == 0) {
				t.Errorf("Close error = %v, want %v", err, tt.wantErrs)
			}
			for _, want := range tt.wantErrs {
				if !errors.Is(err, want) {
					t.Errorf("Close error = %v, want %v", err, want)
				}
			}
			if _, ok := errors.AsType[*WriteError](err); ok != tt.wantWrite {
				t.Errorf("Close error = %T, want *WriteError: %v", err, tt.wantWrite)
			}
			if f.closed != 1 {
				t.Errorf("closed %d times, want 1", f.closed)
			}
			if buf, ok := tt.w.(*bytes.Buffer); ok && buf.String() != tt.wantOut {
				t.Errorf("output = %q, want %q", buf.String(), tt.wantOut)
			}
			if err := w.Close(); f.closed != 1 {
				t.Errorf("second Close closed again, error = %v", err)
			}
		})
	}

	t.Run("closing stdout only flushes", func(t *testing.T) {
		var out bytes.Buffer
		w := Stdout(&coreutils.Runtime{Stdout: &out}, "prog")
		if _, err := w.WriteString("x"); err != nil {
			t.Fatalf("WriteString error = %v", err)
		}
		if err := w.Close(); err != nil || out.String() != "x" {
			t.Errorf("Close = %v, output %q, want nil, %q", err, out.String(), "x")
		}
	})
}

func TestWriterErr(t *testing.T) {
	want := errors.New("disk full")
	w := Stdout(&coreutils.Runtime{Stdout: errWriter{want}}, "prog")
	if err := w.Err(); err != nil {
		t.Fatalf("Err() before failure = %v, want nil", err)
	}
	_, _ = w.WriteString("x")
	_ = w.Flush()
	err := w.Err()
	if !errors.Is(err, want) {
		t.Errorf("Err() = %v, want %v", err, want)
	}
	if _, ok := errors.AsType[*WriteError](err); !ok {
		t.Errorf("Err() = %T, want *WriteError", err)
	}
}

func TestFinishBrokenPipe(t *testing.T) {
	epipePath := &os.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE}
	tests := []struct {
		name       string
		stdout     io.Writer
		err        error
		wantErr    error
		wantCode   int
		wantStderr string
	}{
		{
			name:     "EPIPE on flush exits 141 silently",
			stdout:   errWriter{epipePath},
			wantErr:  syscall.EPIPE,
			wantCode: 141,
		},
		{
			name:     "ErrClosedPipe on flush exits 141 silently",
			stdout:   errWriter{io.ErrClosedPipe},
			wantErr:  io.ErrClosedPipe,
			wantCode: 141,
		},
		{
			name:     "broken pipe flush wins over non-write exit error",
			stdout:   errWriter{epipePath},
			err:      &coreutils.ExitError{Code: 1},
			wantErr:  syscall.EPIPE,
			wantCode: 141,
		},
		{
			name:     "run WriteError with broken pipe exits 141 silently",
			stdout:   &bytes.Buffer{},
			err:      &WriteError{Err: io.ErrClosedPipe},
			wantErr:  io.ErrClosedPipe,
			wantCode: 141,
		},
		{
			name:    "context error wins over broken pipe flush",
			stdout:  errWriter{epipePath},
			err:     context.Canceled,
			wantErr: context.Canceled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			w := Stdout(&coreutils.Runtime{Stdout: tt.stdout, Stderr: &stderr}, "prog")
			if _, err := w.WriteString("x"); err != nil {
				t.Fatalf("WriteString error = %v", err)
			}
			got := w.Finish(2, tt.err)
			if !errors.Is(got, tt.wantErr) {
				t.Errorf("Finish error = %v, want %v", got, tt.wantErr)
			}
			exitErr, ok := errors.AsType[*coreutils.ExitError](got)
			if tt.wantCode != 0 && (!ok || exitErr.Code != tt.wantCode) {
				t.Errorf("Finish error = %v, want exit code %d", got, tt.wantCode)
			}
			if tt.wantCode == 0 && ok {
				t.Errorf("Finish error = %v, want no exit error", got)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
