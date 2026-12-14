package fsx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"
)

func newReadOnlyFS() MemoryFS {
	return MemoryFS{
		"file.txt":      {Data: []byte("hello"), Mode: 0o644},
		"dir/inner.txt": {Data: []byte("inner"), Mode: 0o644},
		"link":          {Data: []byte("file.txt"), Mode: fs.ModeSymlink | 0o777},
	}
}

func assertRefused(t *testing.T, err error, op, path string) {
	t.Helper()
	if !errors.Is(err, ErrReadOnly) {
		t.Fatalf("error = %v, want ErrReadOnly", err)
	}
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		t.Fatalf("error = %T, want a *fs.PathError", err)
	}
	if pathErr.Op != op || pathErr.Path != path {
		t.Errorf("PathError = %q %q, want %q %q", pathErr.Op, pathErr.Path, op, path)
	}
}

func TestReadOnlyFSReads(t *testing.T) {
	fsys := ReadOnlyFS(newReadOnlyFS())

	t.Run("opens and reads a file", func(t *testing.T) {
		f, err := fsys.Open("file.txt")
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		defer f.Close()

		data, err := io.ReadAll(f)
		if err != nil {
			t.Fatalf("ReadAll() error = %v", err)
		}
		if got, want := string(data), "hello"; got != want {
			t.Errorf("ReadAll() = %q, want %q", got, want)
		}
	})

	t.Run("stats a file", func(t *testing.T) {
		fi, err := fs.Stat(fsys, "file.txt")
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if got, want := fi.Name(), "file.txt"; got != want {
			t.Errorf("Name() = %q, want %q", got, want)
		}
	})

	t.Run("lists a directory", func(t *testing.T) {
		entries, err := fs.ReadDir(fsys, ".")
		if err != nil {
			t.Fatalf("ReadDir() error = %v", err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		if got, want := strings.Join(names, ","), "dir,file.txt,link"; got != want {
			t.Errorf("ReadDir() names = %q, want %q", got, want)
		}
	})

	t.Run("reads a file in one call", func(t *testing.T) {
		data, err := fs.ReadFile(fsys, "file.txt")
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if got, want := string(data), "hello"; got != want {
			t.Errorf("ReadFile() = %q, want %q", got, want)
		}
	})

	t.Run("reads a symbolic link", func(t *testing.T) {
		target, err := fsys.ReadLink("link")
		if err != nil {
			t.Fatalf("ReadLink() error = %v", err)
		}
		if got, want := target, "file.txt"; got != want {
			t.Errorf("ReadLink() = %q, want %q", got, want)
		}
	})
}

func TestReadOnlyFSWrites(t *testing.T) {
	writes := []struct {
		name string
		op   string
		path string
		call func(FS) error
	}{
		{
			name: "OpenFile",
			op:   "open",
			path: "new.txt",
			call: func(fsys FS) error {
				_, err := fsys.OpenFile("new.txt", os.O_WRONLY|os.O_CREATE, 0o644)
				return err
			},
		},
		{
			name: "Chtimes",
			op:   "chtimes",
			path: "file.txt",
			call: func(fsys FS) error {
				return fsys.Chtimes("file.txt", time.Now(), time.Now())
			},
		},
		{
			name: "Chmod",
			op:   "chmod",
			path: "file.txt",
			call: func(fsys FS) error { return fsys.Chmod("file.txt", 0o600) },
		},
		{
			name: "Mkdir",
			op:   "mkdir",
			path: "newdir",
			call: func(fsys FS) error { return fsys.Mkdir("newdir", 0o755) },
		},
		{
			name: "Remove",
			op:   "remove",
			path: "file.txt",
			call: func(fsys FS) error { return fsys.Remove("file.txt") },
		},
		{
			name: "Rename",
			op:   "rename",
			path: "file.txt",
			call: func(fsys FS) error { return fsys.Rename("file.txt", "moved.txt") },
		},
		{
			name: "Link",
			op:   "link",
			path: "file.txt",
			call: func(fsys FS) error { return fsys.Link("file.txt", "hard.txt") },
		},
		{
			name: "Symlink",
			op:   "symlink",
			path: "sym.txt",
			call: func(fsys FS) error { return fsys.Symlink("file.txt", "sym.txt") },
		},
	}

	t.Run("refuses every write", func(t *testing.T) {
		for _, tc := range writes {
			t.Run(tc.name, func(t *testing.T) {
				assertRefused(t, tc.call(ReadOnlyFS(newReadOnlyFS())), tc.op, tc.path)
			})
		}
	})

	t.Run("Chown", func(t *testing.T) {
		fsys, ok := ReadOnlyFS(newReadOnlyFS()).(ChownFS)
		if !ok {
			t.Fatal("want a ChownFS")
		}
		assertRefused(t, fsys.Chown("file.txt", 1, 1), "chown", "file.txt")
	})

	t.Run("leaves the file system untouched", func(t *testing.T) {
		fsys := newReadOnlyFS()
		for _, tc := range writes {
			tc.call(ReadOnlyFS(fsys))
		}

		data, err := fs.ReadFile(fsys, "file.txt")
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if got, want := string(data), "hello"; got != want {
			t.Errorf("file.txt = %q, want %q", got, want)
		}
		for _, name := range []string{"new.txt", "moved.txt", "hard.txt", "sym.txt", "newdir"} {
			if _, err := fs.Stat(fsys, name); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Stat(%q) error = %v, want fs.ErrNotExist", name, err)
			}
		}
	})
}

func TestReadOnlyFSOpenFileReads(t *testing.T) {
	fsys := ReadOnlyFS(newReadOnlyFS())

	f, err := fsys.OpenFile("file.txt", os.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("OpenFile() error = %v", err)
	}
	defer f.Close()

	data, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if got, want := string(data), "hello"; got != want {
		t.Errorf("ReadAll() = %q, want %q", got, want)
	}
}

func TestReadOnlyFSOpenFileFlags(t *testing.T) {
	flags := []struct {
		name string
		flag int
	}{
		{"O_WRONLY", os.O_WRONLY},
		{"O_RDWR", os.O_RDWR},
		{"O_CREATE", os.O_RDONLY | os.O_CREATE},
		{"O_TRUNC", os.O_RDONLY | os.O_TRUNC},
		{"O_APPEND", os.O_RDONLY | os.O_APPEND},
		{"O_EXCL", os.O_RDONLY | os.O_EXCL},
	}

	for _, tc := range flags {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadOnlyFS(newReadOnlyFS()).OpenFile("file.txt", tc.flag, 0o644)
			if !errors.Is(err, ErrReadOnly) {
				t.Errorf("OpenFile() error = %v, want ErrReadOnly", err)
			}
		})
	}
}

func TestReadOnlyFSSub(t *testing.T) {
	t.Run("reads a subdirectory", func(t *testing.T) {
		sub, err := fs.Sub(ReadOnlyFS(newReadOnlyFS()), "dir")
		if err != nil {
			t.Fatalf("Sub() error = %v", err)
		}

		data, err := fs.ReadFile(sub, "inner.txt")
		if err != nil {
			t.Fatalf("ReadFile() error = %v", err)
		}
		if got, want := string(data), "inner"; got != want {
			t.Errorf("ReadFile() = %q, want %q", got, want)
		}
	})

	t.Run("keeps a subdirectory read-only", func(t *testing.T) {
		sub, err := fs.Sub(ReadOnlyFS(subFS{MemoryFS: newReadOnlyFS()}), "dir")
		if err != nil {
			t.Fatalf("Sub() error = %v", err)
		}
		fsys, ok := sub.(FS)
		if !ok {
			t.Fatalf("Sub() = %T, want an FS", sub)
		}

		if err := fsys.Remove("inner.txt"); !errors.Is(err, ErrReadOnly) {
			t.Errorf("Remove() error = %v, want ErrReadOnly", err)
		}
	})
}

// subFS makes MemoryFS implement fs.SubFS, returning a writable view of the
// whole file system.
type subFS struct {
	MemoryFS
}

func (f subFS) Sub(dir string) (fs.FS, error) {
	return f.MemoryFS, nil
}

func TestReadOnlyFSCapabilities(t *testing.T) {
	var fsys any = ReadOnlyFS(newReadOnlyFS())

	if _, ok := fsys.(fs.StatFS); !ok {
		t.Error("want fs.StatFS")
	}
	if _, ok := fsys.(fs.ReadDirFS); !ok {
		t.Error("want fs.ReadDirFS")
	}
	if _, ok := fsys.(fs.ReadFileFS); !ok {
		t.Error("want fs.ReadFileFS")
	}
	if _, ok := fsys.(fs.GlobFS); !ok {
		t.Error("want fs.GlobFS")
	}
	if _, ok := fsys.(fs.SubFS); !ok {
		t.Error("want fs.SubFS")
	}
	if _, ok := fsys.(SyncFS); ok {
		t.Error("want no SyncFS")
	}
}

func TestReadOnlyFSGlob(t *testing.T) {
	matches, err := fs.Glob(ReadOnlyFS(newReadOnlyFS()), "*.txt")
	if err != nil {
		t.Fatalf("Glob() error = %v", err)
	}
	if got, want := strings.Join(matches, ","), "file.txt"; got != want {
		t.Errorf("Glob() = %q, want %q", got, want)
	}
}
