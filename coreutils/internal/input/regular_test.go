package input

import (
	"io"
	"io/fs"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/ctxio"
	"charm.land/turtle/fsx"
)

func TestRegular(t *testing.T) {
	files := fsx.MemoryFS{
		"file.txt":  {Data: []byte("hello")},
		"empty.txt": {Data: []byte("")},
		"fifo":      {Data: []byte("hello"), Mode: fs.ModeNamedPipe},
		"dir":       {Mode: fs.ModeDir | 0o755},
	}
	tests := []struct {
		name     string
		in       Input
		stdin    io.Reader
		wantSize int64
		wantOK   bool
	}{
		{name: "regular file", in: Input{Name: "file.txt"}, wantSize: 5, wantOK: true},
		{name: "empty file", in: Input{Name: "empty.txt"}},
		{name: "named pipe", in: Input{Name: "fifo"}},
		{name: "directory", in: Input{Name: "dir"}},
		{name: "standard input", in: Input{Stdin: true}, stdin: strings.NewReader("hello")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rt := &coreutils.Runtime{FS: files, Stdin: tt.stdin}
			rc, err := Open(rt, t.Context(), tt.in)
			if err != nil {
				t.Fatalf("Open error = %v", err)
			}
			defer rc.Close()

			f, size, ok := Regular(rc)
			if ok != tt.wantOK || size != tt.wantSize {
				t.Errorf("Regular() = %d, %v, want %d, %v", size, ok, tt.wantSize, tt.wantOK)
			}
			if ok != (f != nil) {
				t.Errorf("Regular() file = %v, want it only when ok", f)
			}
		})
	}

	t.Run("reader not from Open", func(t *testing.T) {
		if _, _, ok := Regular(io.NopCloser(strings.NewReader("hello"))); ok {
			t.Error("Regular() ok = true, want false")
		}
	})

	t.Run("reader without a file", func(t *testing.T) {
		rc := ctxio.ReadCloser{Ctx: t.Context(), RC: io.NopCloser(strings.NewReader("hello"))}
		if _, _, ok := Regular(rc); ok {
			t.Error("Regular() ok = true, want false")
		}
	})
}
