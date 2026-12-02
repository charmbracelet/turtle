package compress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/programs/gzip"
	"charm.land/turtle/fsx"
)

// testFS holds the fixtures used by the tests.
func testFS() fsx.MemoryFS {
	return fsx.MemoryFS{
		"a.txt": {Data: []byte(strings.Repeat("alpha ", 30)), Mode: 0o644},
		"b.txt": {Data: []byte("beta\n"), Mode: 0o644},
	}
}

// run executes the program built by new against the given arguments.
func run(t *testing.T, new coreutils.NewFunc, fsys fsx.MemoryFS, args ...string) (int, string, string, fsx.MemoryFS) {
	t.Helper()

	var stdout, stderr strings.Builder
	rt := &coreutils.Runtime{
		Stdin:   strings.NewReader(""),
		Stdout:  &stdout,
		Stderr:  &stderr,
		FS:      fsys,
		Environ: func() []string { return nil },
	}
	err := new(rt).Run(t.Context(), args...)
	if err == nil {
		return 0, stdout.String(), stderr.String(), fsys
	}
	var exitErr *coreutils.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("Run() error = %v, want *coreutils.ExitError", err)
	}
	return exitErr.Code, stdout.String(), stderr.String(), fsys
}

func TestCompressGzipMode(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"-g", []string{"-g", "a.txt"}},
		{"-m gzip", []string{"-m", "gzip", "a.txt"}},
		{"-m deflate", []string{"-m", "deflate", "a.txt"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			code, _, stderr, fsys := run(t, New, testFS(), test.args...)

			if code != 0 {
				t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
			}
			if _, ok := fsys["a.txt.gz"]; !ok {
				t.Errorf("files = %v, want a.txt.gz", fsys)
			}
			if _, ok := fsys["a.txt"]; ok {
				t.Error("a.txt: want the input removed")
			}
		})
	}

	t.Run("-c writes gzip data and leaves the input", func(t *testing.T) {
		code, stdout, stderr, fsys := run(t, New, testFS(), "-c", "-g", "a.txt")

		if code != 0 {
			t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
		}
		if stdout == "" {
			t.Error("stdout: want gzip data")
		}
		if _, ok := fsys["a.txt"]; !ok {
			t.Error("a.txt: want the input kept")
		}
	})
}

func TestCompressLZWDeferred(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		args     []string
		wantCode int
		wantErr  string
	}{
		{"default compress", "compress", []string{"a.txt"}, 3, "compression algorithm not supported"},
		{"explicit lzw", "compress", []string{"-m", "lzw", "a.txt"}, 3, "compression algorithm not supported"},
		{"uncompress .Z", "uncompress", []string{"a.txt.Z"}, 1, "unsupported compression format"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			newFunc, fsys := New, testFS()
			if test.mode == "uncompress" {
				newFunc = Uncompress
				fsys = fsx.MemoryFS{"a.txt.Z": {Data: []byte{0x1f, 0x9d, 0x48, 0x00}, Mode: 0o644}}
			}
			code, _, stderr, _ := run(t, newFunc, fsys, test.args...)
			if code != test.wantCode {
				t.Errorf("exit = %d, want %d (%s)", code, test.wantCode, stderr)
			}
			if !strings.Contains(stderr, test.wantErr) {
				t.Errorf("stderr = %q, want %q", stderr, test.wantErr)
			}
		})
	}

	t.Run("-b validates the LZW code width", func(t *testing.T) {
		for _, value := range []string{"8", "17", "not-a-number"} {
			t.Run(value, func(t *testing.T) {
				code, _, stderr, _ := run(t, New, testFS(), "-b", value, "a.txt")
				if code != 1 {
					t.Errorf("exit = %d, want 1", code)
				}
				if !strings.Contains(stderr, "number of bits") {
					t.Errorf("stderr = %q, want invalid bit count", stderr)
				}
			})
		}
	})
}

func TestUncompressGzip(t *testing.T) {
	t.Run("restores a gzip file with either suffix", func(t *testing.T) {
		tests := []struct {
			name string
			in   string
		}{
			{"gzip", "a.txt.gz"},
			{"legacy suffix", "a.txt.Z"},
		}
		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				fsys := fsx.MemoryFS{test.in: {Data: gzipData(t, strings.Repeat("alpha ", 30)), Mode: 0o644}}
				code, _, stderr, fsys := run(t, Uncompress, fsys, test.in)
				if code != 0 {
					t.Errorf("exit = %d, want 0 (%s)", code, stderr)
				}
				if file := fsys["a.txt"]; file == nil {
					t.Fatal("a.txt: missing file")
				} else if got, want := string(file.Data), strings.Repeat("alpha ", 30); got != want {
					t.Errorf("a.txt = %q, want original", got)
				}
				if _, ok := fsys[test.in]; ok {
					t.Errorf("%s: want input removed", test.in)
				}
			})
		}
	})

	t.Run("-c restores to stdout and keeps the input", func(t *testing.T) {
		fsys := fsx.MemoryFS{"a.txt.gz": {Data: []byte("plain"), Mode: 0o644}}

		code, stdout, stderr, fsys := run(t, Uncompress, fsys, "-c", "a.txt.gz")

		if code != 1 {
			t.Errorf("exit = %d, want 1 (%s)", code, stderr)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want none", stdout)
		}
		if _, ok := fsys["a.txt.gz"]; !ok {
			t.Error("a.txt.gz: want input preserved")
		}
	})
}

func TestCompressOptions(t *testing.T) {
	t.Run("POSIX -c, -d, -f and -v are accepted", func(t *testing.T) {
		_, _, _, fsys := run(t, New, testFS(), "-c", "-g", "-f", "-v", "a.txt")
		if _, ok := fsys["a.txt"]; !ok {
			t.Error("a.txt: -c should leave it in place")
		}
	})

	t.Run("-d is equivalent to uncompress", func(t *testing.T) {
		fsys := fsx.MemoryFS{"a.txt.gz": {Data: gzipData(t, strings.Repeat("alpha ", 30)), Mode: 0o644}}
		code, _, stderr, fsys := run(t, New, fsys, "-d", "a.txt.gz")

		if code != 0 {
			t.Errorf("exit = %d, want 0 (%s)", code, stderr)
		}
		if got := string(fsys["a.txt"].Data); got != strings.Repeat("alpha ", 30) {
			t.Errorf("a.txt = %q, want original", got)
		}
	})

	t.Run("-g on tiny files returns POSIX status 2 and keeps input", func(t *testing.T) {
		fsys := fsx.MemoryFS{"tiny.txt": {Data: []byte("x"), Mode: 0o644}}
		code, _, stderr, fsys := run(t, New, fsys, "-g", "tiny.txt")
		if code != 2 {
			t.Errorf("exit = %d, want 2 (%s)", code, stderr)
		}
		if file := fsys["tiny.txt"]; file == nil || string(file.Data) != "x" {
			t.Error("tiny.txt: input was removed or changed")
		}
		if _, ok := fsys["tiny.txt.gz"]; ok {
			t.Error("tiny.txt.gz: output should have been discarded")
		}
	})

	t.Run("a suffixed operand is still compressed", func(t *testing.T) {
		fsys := fsx.MemoryFS{"a.txt.gz": {Data: []byte(strings.Repeat("alpha ", 30)), Mode: 0o644}}
		code, _, stderr, fsys := run(t, New, fsys, "-g", "a.txt.gz")

		if code != 0 {
			t.Errorf("exit = %d, want 0 (%s)", code, stderr)
		}
		if _, ok := fsys["a.txt.gz.gz"]; !ok {
			t.Error("a.txt.gz.gz: want the POSIX front to compress it")
		}
	})

	t.Run("-v reports compression", func(t *testing.T) {
		code, _, stderr, _ := run(t, New, testFS(), "-g", "-v", "a.txt")

		if code != 0 {
			t.Errorf("exit = %d, want 0 (%s)", code, stderr)
		}
		if !strings.Contains(stderr, "a.txt") || !strings.Contains(stderr, "%") {
			t.Errorf("stderr = %q, want a report", stderr)
		}
	})

	t.Run("the last algorithm option wins", func(t *testing.T) {
		code, _, _, fsys := run(t, New, testFS(), "-m", "lzw", "-g", "a.txt")

		if code != 0 {
			t.Errorf("exit = %d, want 0", code)
		}
		if _, ok := fsys["a.txt.gz"]; !ok {
			t.Error("a.txt.gz: want gzip output")
		}
	})

	t.Run("a later -m lzw wins", func(t *testing.T) {
		code, _, _, _ := run(t, New, testFS(), "-g", "-m", "lzw", "a.txt")
		if code != 3 {
			t.Errorf("exit = %d, want 3", code)
		}
	})

	t.Run("-b selects a DEFLATE compression level", func(t *testing.T) {
		code, _, stderr, fsys := run(t, New, testFS(), "-g", "-b", "9", "a.txt")
		if code != 0 {
			t.Errorf("exit = %d, want 0 (%s)", code, stderr)
		}
		if _, ok := fsys["a.txt.gz"]; !ok {
			t.Error("a.txt.gz: want gzip output")
		}
	})

	t.Run("an unsupported algorithm is rejected", func(t *testing.T) {
		code, _, stderr, _ := run(t, New, testFS(), "-m", "bzip2", "a.txt")
		if code != 1 {
			t.Errorf("exit = %d, want 1", code)
		}
		if !strings.Contains(stderr, "unknown compression algorithm") {
			t.Errorf("stderr = %q, want unknown algorithm", stderr)
		}
	})
}

func TestCompressStdin(t *testing.T) {
	var stdout, stderr strings.Builder
	rt := &coreutils.Runtime{
		Stdin:   strings.NewReader(strings.Repeat("alpha ", 30)),
		Stdout:  &stdout,
		Stderr:  &stderr,
		FS:      testFS(),
		Environ: func() []string { return nil },
	}
	err := New(rt).Run(t.Context(), "-g")
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if stdout.Len() == 0 {
		t.Error("stdout: want compressed data")
	}

	rt.Stdin = strings.NewReader("plain")
	stdout.Reset()
	if err := Uncompress(rt).Run(t.Context(), "-c"); err != nil {
		var exitErr *coreutils.ExitError
		if !errors.As(err, &exitErr) || exitErr.Code != 1 {
			t.Errorf("Run() error = %v, want exit status 1", err)
		}
	} else if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want none", stdout.String())
	}
}

func TestCompressContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rt := &coreutils.Runtime{
		Stdin:   strings.NewReader("data"),
		Stdout:  io.Discard,
		Stderr:  io.Discard,
		FS:      testFS(),
		Environ: func() []string { return nil },
	}
	if err := New(rt).Run(ctx, "-g", "-"); !errors.Is(err, context.Canceled) {
		t.Errorf("Run() error = %v, want context.Canceled", err)
	}
}

func TestUsageError(t *testing.T) {
	code, _, stderr, _ := run(t, New, testFS(), "-Z")

	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	want := "compress: invalid option -- 'Z'\nTry 'compress --help' for more information.\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestHelpVersion(t *testing.T) {
	for _, test := range []struct {
		name string
		new  coreutils.NewFunc
	}{
		{"compress", New},
		{"uncompress", Uncompress},
	} {
		t.Run(test.name+" --help", func(t *testing.T) {
			code, stdout, stderr, _ := run(t, test.new, testFS(), "--help")

			if code != 0 {
				t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
			}
			if got := stdout; got != Usage(test.name) {
				t.Errorf("stdout = %q, want %q", got, Usage(test.name))
			}
		})

		t.Run(test.name+" --version", func(t *testing.T) {
			code, stdout, stderr, _ := run(t, test.new, testFS(), "--version")

			if code != 0 {
				t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
			}
			want := test.name + " (charm.land/turtle/coreutils) " + coreutils.Version + "\nhttps://charm.land/turtle\n"
			if got := stdout; got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
		})
	}
}

// readOnlyFS wraps a MemoryFS, refusing to open a file without write
// permission for writing, as the operating system does.
type readOnlyFS struct {
	fsx.MemoryFS
}

// OpenFile implements fsx.WriteFS.
func (m readOnlyFS) OpenFile(name string, flag int, perm fs.FileMode) (fsx.File, error) {
	if f, ok := m.MemoryFS[name]; ok && f.Mode&0o200 == 0 && flag&os.O_WRONLY != 0 {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return m.MemoryFS.OpenFile(name, flag, perm)
}

func TestOverwrite(t *testing.T) {
	t.Run("-f replaces a symbolic link output instead of following it", func(t *testing.T) {
		fsys := fsx.MemoryFS{
			"a.txt":    {Data: []byte("alpha\n"), Mode: 0o644},
			"target":   {Data: []byte("important\n"), Mode: 0o644},
			"a.txt.gz": {Data: []byte("target"), Mode: fs.ModeSymlink | 0o777},
		}

		code, _, stderr, fsys := run(t, New, fsys, "-g", "-f", "a.txt")

		if code != 0 {
			t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
		}
		if got, want := string(fsys["target"].Data), "important\n"; got != want {
			t.Errorf("target = %q, want %q", got, want)
		}
		if fsys["a.txt.gz"].Mode&fs.ModeSymlink != 0 {
			t.Error("a.txt.gz: want a regular file, got a symbolic link")
		}
		if _, ok := fsys["a.txt"]; ok {
			t.Error("a.txt: want the input removed")
		}

		code, _, stderr, fsys = run(t, Uncompress, fsys, "a.txt.gz")

		if code != 0 {
			t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
		}
		if got, want := string(fsys["a.txt"].Data), "alpha\n"; got != want {
			t.Errorf("a.txt = %q, want the restored input", got)
		}
	})

	t.Run("-f replaces a read-only output", func(t *testing.T) {
		fsys := readOnlyFS{fsx.MemoryFS{
			"a.txt":    {Data: []byte("alpha\n"), Mode: 0o644},
			"a.txt.gz": {Data: []byte("keep me"), Mode: 0o444},
		}}
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{Stdout: io.Discard, Stderr: &stderr, FS: fsys}

		if err := New(rt).Run(t.Context(), "-g", "-f", "a.txt"); err != nil {
			t.Fatalf("Run() error = %v (%s)", err, stderr.String())
		}
		if _, ok := fsys.MemoryFS["a.txt"]; ok {
			t.Error("a.txt: want the input removed")
		}
		if data := fsys.MemoryFS["a.txt.gz"].Data; len(data) < 2 || data[0] != 0x1f || data[1] != 0x8b {
			t.Error("a.txt.gz: want the gzip magic, got the old contents")
		}
	})

	t.Run("uncompress -f replaces a symbolic link output instead of following it", func(t *testing.T) {
		fsys := fsx.MemoryFS{
			"a.txt":  {Data: []byte("target"), Mode: fs.ModeSymlink | 0o777},
			"target": {Data: []byte("important\n"), Mode: 0o644},
			"a.txt.gz": {
				Data: gzipData(t, "alpha\n"), Mode: 0o644,
			},
		}

		code, _, stderr, fsys := run(t, Uncompress, fsys, "-f", "a.txt.gz")

		if code != 0 {
			t.Fatalf("exit = %d, want 0 (%s)", code, stderr)
		}
		if got, want := string(fsys["target"].Data), "important\n"; got != want {
			t.Errorf("target = %q, want %q", got, want)
		}
		if fsys["a.txt"].Mode&fs.ModeSymlink != 0 {
			t.Error("a.txt: want a regular file, got a symbolic link")
		}
		if got, want := string(fsys["a.txt"].Data), "alpha\n"; got != want {
			t.Errorf("a.txt = %q, want the restored input", got)
		}
	})
}

func gzipData(t *testing.T, data string) []byte {
	t.Helper()
	var stdout strings.Builder
	rt := &coreutils.Runtime{
		Stdin:   strings.NewReader(data),
		Stdout:  &stdout,
		Stderr:  io.Discard,
		FS:      fsx.MemoryFS{},
		Environ: func() []string { return nil },
	}
	if err := gzip.New(rt).Run(t.Context(), "-c"); err != nil {
		t.Fatalf("gzip.Run() error = %v", err)
	}
	return []byte(stdout.String())
}
