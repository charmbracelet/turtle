package resize

import (
	"errors"
	"io/fs"
	"os"
	"testing"

	"charm.land/turtle/fsx"
)

// wrapFS opens files wrapped by wrap, hiding the methods it drops.
type wrapFS struct {
	fsx.MemoryFS
	wrap func(fsx.File) fsx.File
}

func (m wrapFS) OpenFile(name string, flag int, perm fs.FileMode) (fsx.File, error) {
	f, err := m.MemoryFS.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return m.wrap(f), nil
}

// plainFile hides everything but the fsx.File methods.
type plainFile struct {
	fsx.File
}

// truncFile can be truncated but not seeked.
type truncFile struct {
	fsx.File
}

func (f truncFile) Truncate(size int64) error {
	return f.File.(fsx.TruncateFile).Truncate(size)
}

func TestFile(t *testing.T) {
	plain := func(f fsx.File) fsx.File { return plainFile{f} }
	trunc := func(f fsx.File) fsx.File { return truncFile{f} }
	tests := []struct {
		name string
		wrap func(fsx.File) fsx.File
		data string
		size int64
		want string
	}{
		{"shrinks in place", nil, "hello", 2, "he"},
		{"grows in place", nil, "ab", 4, "ab\x00\x00"},
		{"shrinks through a rewrite", plain, "hello", 2, "he"},
		{"grows through a rewrite", plain, "ab", 4, "ab\x00\x00"},
		{"rewrites an unseekable file", trunc, "hello", 3, "hel"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mem := fsx.MemoryFS{"f": {Data: []byte(test.data), Mode: 0o644}}
			var fsys FS = mem
			if test.wrap != nil {
				fsys = wrapFS{mem, test.wrap}
			}
			f, err := fsys.OpenFile("f", os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			f, err = File(fsys, "f", f, os.O_WRONLY, test.size)
			if err != nil {
				t.Fatalf("File() error = %v", err)
			}
			// The offset is left at the new size.
			if _, err := f.Write([]byte("!")); err != nil {
				t.Fatal(err)
			}
			f.Close()
			if got := string(mem["f"].Data); got != test.want+"!" {
				t.Errorf("File() left %q, want %q", got, test.want+"!")
			}
		})
	}
}

func TestFileError(t *testing.T) {
	mem := fsx.MemoryFS{"f": {Data: []byte("hello"), Mode: 0o644}}
	f, err := mem.OpenFile("f", os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	_, err = File(mem, "f", f, os.O_RDONLY, 2)
	if rerr, ok := errors.AsType[*Error](err); !ok || rerr.Op != OpTruncate {
		t.Errorf("File() error = %v, want a truncate *Error", err)
	}
}
