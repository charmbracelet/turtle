package ctxio

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestCopy(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789abcdef"), bufSize/8+3)
	boom := errors.New("boom")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		name    string
		ctx     func(t *testing.T) (context.Context, context.CancelFunc)
		src     func(data []byte, cancel context.CancelFunc) io.Reader
		dst     io.Writer
		data    []byte
		errIs   error
		partial bool
	}{
		{name: "empty", data: nil},
		{name: "small", data: []byte("hello")},
		{name: "several buffers", data: data},
		{
			name:  "cancelled before",
			ctx:   func(*testing.T) (context.Context, context.CancelFunc) { return cancelled, func() {} },
			data:  data,
			errIs: context.Canceled,
		},
		{
			name: "cancelled midway",
			src: func(data []byte, cancel context.CancelFunc) io.Reader {
				return &cancelReader{r: bytes.NewReader(data), cancel: cancel}
			},
			data:    data,
			errIs:   context.Canceled,
			partial: true,
		},
		{
			name:  "write error",
			dst:   errWriter{boom},
			data:  data,
			errIs: boom,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			if tt.ctx != nil {
				ctx, cancel = tt.ctx(t)
			}
			defer cancel()
			var src io.Reader = bytes.NewReader(tt.data)
			if tt.src != nil {
				src = tt.src(tt.data, cancel)
			}
			var buf bytes.Buffer
			dst := tt.dst
			if dst == nil {
				dst = &buf
			}
			n, err := Copy(ctx, dst, src)
			switch {
			case tt.errIs != nil:
				if !errors.Is(err, tt.errIs) {
					t.Fatalf("Copy() error = %v, want %v", err, tt.errIs)
				}
				if tt.partial && (n == 0 || n >= int64(len(tt.data))) {
					t.Errorf("Copy() = %d bytes, want a partial copy", n)
				}
				if !tt.partial && n != 0 {
					t.Errorf("Copy() = %d bytes, want 0", n)
				}
			case err != nil:
				t.Fatalf("Copy() error = %v", err)
			case n != int64(len(tt.data)) || !bytes.Equal(buf.Bytes(), tt.data):
				t.Errorf("Copy() = %d bytes, want %d", n, len(tt.data))
			}
		})
	}

	t.Run("files", func(t *testing.T) {
		src, dst := openFiles(t, data)
		n, err := Copy(t.Context(), dst, src)
		if err != nil {
			t.Fatalf("Copy() error = %v", err)
		}
		got, err := os.ReadFile(dst.Name())
		if err != nil {
			t.Fatal(err)
		}
		if n != int64(len(data)) || !bytes.Equal(got, data) {
			t.Errorf("Copy() = %d bytes, file has %d, want %d", n, len(got), len(data))
		}
	})
}

// openFiles opens a source file holding data and an empty destination.
func openFiles(t *testing.T, data []byte) (src, dst *os.File) {
	t.Helper()
	dir := t.TempDir()
	srcName := filepath.Join(dir, "src")
	if err := os.WriteFile(srcName, data, 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(srcName)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { src.Close() })
	dst, err = os.Create(filepath.Join(dir, "dst"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dst.Close() })
	return src, dst
}

// cancelReader cancels its context after its first read.
type cancelReader struct {
	r      io.Reader
	cancel context.CancelFunc
}

func (c *cancelReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.cancel()
	return n, err
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }
