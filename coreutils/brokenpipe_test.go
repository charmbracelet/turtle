package coreutils_test

import (
	archtar "archive/tar"
	archzip "archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/programs/basename"
	"charm.land/turtle/coreutils/programs/bc"
	"charm.land/turtle/coreutils/programs/cat"
	"charm.land/turtle/coreutils/programs/cksum"
	"charm.land/turtle/coreutils/programs/cmp"
	"charm.land/turtle/coreutils/programs/csplit"
	"charm.land/turtle/coreutils/programs/date"
	"charm.land/turtle/coreutils/programs/dd"
	"charm.land/turtle/coreutils/programs/dirname"
	"charm.land/turtle/coreutils/programs/du"
	"charm.land/turtle/coreutils/programs/echo"
	"charm.land/turtle/coreutils/programs/env"
	"charm.land/turtle/coreutils/programs/expr"
	"charm.land/turtle/coreutils/programs/find"
	"charm.land/turtle/coreutils/programs/grep"
	"charm.land/turtle/coreutils/programs/gzip"
	"charm.land/turtle/coreutils/programs/ls"
	"charm.land/turtle/coreutils/programs/md5sum"
	"charm.land/turtle/coreutils/programs/mktemp"
	"charm.land/turtle/coreutils/programs/nl"
	"charm.land/turtle/coreutils/programs/nproc"
	"charm.land/turtle/coreutils/programs/numfmt"
	"charm.land/turtle/coreutils/programs/pr"
	"charm.land/turtle/coreutils/programs/printenv"
	"charm.land/turtle/coreutils/programs/printf"
	"charm.land/turtle/coreutils/programs/pwd"
	"charm.land/turtle/coreutils/programs/sed"
	"charm.land/turtle/coreutils/programs/seq"
	"charm.land/turtle/coreutils/programs/shuf"
	"charm.land/turtle/coreutils/programs/sort"
	"charm.land/turtle/coreutils/programs/split"
	"charm.land/turtle/coreutils/programs/stat"
	"charm.land/turtle/coreutils/programs/sum"
	"charm.land/turtle/coreutils/programs/tar"
	"charm.land/turtle/coreutils/programs/tee"
	"charm.land/turtle/coreutils/programs/tr"
	"charm.land/turtle/coreutils/programs/tty"
	"charm.land/turtle/coreutils/programs/turtlebox"
	"charm.land/turtle/coreutils/programs/uname"
	"charm.land/turtle/coreutils/programs/unzip"
	"charm.land/turtle/coreutils/programs/wc"
	"charm.land/turtle/coreutils/programs/yes"
	"charm.land/turtle/coreutils/programs/zip"
	"charm.land/turtle/fsx"
)

const sigpipeExit = 141

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

// infiniteReader yields repeated lines until stopped by the caller, counting
// bytes read so tests can verify writers stop promptly on a broken pipe.
type infiniteReader struct {
	line  []byte
	reads atomic.Int64
}

func (r *infiniteReader) Read(p []byte) (int, error) {
	n := copy(p, r.line)
	r.reads.Add(int64(n))
	return n, nil
}

func closedOSPipe(t *testing.T) io.Writer {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe() error = %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	if err := r.Close(); err != nil {
		t.Fatalf("close read end: %v", err)
	}
	return w
}

func closedIOPipe(t *testing.T) io.Writer {
	t.Helper()
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	if err := r.Close(); err != nil {
		t.Fatalf("close read end: %v", err)
	}
	return w
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	exitErr, ok := errors.AsType[*coreutils.ExitError](err)
	if !ok {
		t.Fatalf("expected *coreutils.ExitError, got %T: %v", err, err)
	}
	return exitErr.Code
}

func TestBrokenPipeDirect(t *testing.T) {
	t.Parallel()

	// Sample input larger than a single line so both buffered and unbuffered
	// writers hit the closed pipe on Write or Flush.
	sample := strings.Repeat("alpha 12345\n", 100)
	var tarBuf bytes.Buffer
	tw := archtar.NewWriter(&tarBuf)
	_ = tw.WriteHeader(&archtar.Header{Name: "a.txt", Mode: 0o644, Size: int64(len(sample))})
	_, _ = tw.Write([]byte(sample))
	_ = tw.Close()
	tarData := tarBuf.Bytes()

	var zipBuf bytes.Buffer
	zw := archzip.NewWriter(&zipBuf)
	if w, err := zw.Create("a.txt"); err == nil {
		_, _ = w.Write([]byte(sample))
	}
	_ = zw.Close()
	zipData := zipBuf.Bytes()

	sumBytes := md5.Sum([]byte("x\n"))
	checksums := hex.EncodeToString(sumBytes[:]) + "  dir/a\n"

	baseFS := func() fsx.MemoryFS {
		return fsx.MemoryFS{
			"f.txt":    {Data: []byte(sample)},
			"dir/a":    {Data: []byte("x\n")},
			"dir/b":    {Data: []byte("y\n")},
			"num.txt":  {Data: []byte("1024\n2048\n")},
			"sums.md5": {Data: []byte(checksums)},
			"a.tar":    {Data: tarData},
			"a.zip":    {Data: zipData},
		}
	}

	programs := []struct {
		name  string
		new   coreutils.NewFunc
		args  []string
		stdin string
	}{
		{"cat", cat.New, []string{"f.txt"}, ""},
		{"cat --help", cat.New, []string{"--help"}, ""},
		{"cat -n", cat.New, []string{"-n", "f.txt"}, ""},
		{"bc", bc.New, nil, "1+1\n"},
		{"grep", grep.New, []string{"-n", "alpha", "f.txt"}, ""},
		{"sort", sort.New, []string{"f.txt"}, ""},
		{"nl", nl.New, []string{"f.txt"}, ""},
		{"tr", tr.New, []string{"a-z", "A-Z"}, sample},
		{"pr", pr.New, []string{"f.txt"}, ""},
		{"md5sum", md5sum.New, []string{"f.txt"}, ""},
		{"seq", seq.New, []string{"1", "100"}, ""},
		{"shuf", shuf.New, []string{"f.txt"}, ""},
		{"numfmt", numfmt.New, []string{"--to=iec"}, "1024\n2048\n"},
		{"sum", sum.New, []string{"f.txt"}, ""},
		{"cksum", cksum.New, []string{"f.txt"}, ""},
		{"date", date.New, []string{"+%Y"}, ""},
		{"nproc", nproc.New, nil, ""},
		{"expr", expr.New, []string{"1", "+", "1"}, ""},
		{"sed", sed.New, []string{"-n", "p", "f.txt"}, ""},
		{"dd", dd.New, []string{"if=f.txt"}, ""},
		{"split chunk", split.New, []string{"-n", "1/2", "f.txt"}, ""},
		{"yes", yes.New, nil, ""},
		{"ls", ls.New, []string{"dir"}, ""},
		{"find", find.New, []string{"dir"}, ""},
		{"echo", echo.New, []string{"hello"}, ""},
		{"printf", printf.New, []string{"%s\n", "hello"}, ""},
		{"pwd", pwd.New, nil, ""},
		{"basename", basename.New, []string{"/a/b"}, ""},
		{"dirname", dirname.New, []string{"/a/b"}, ""},
		{"env", env.New, nil, ""},
		{"printenv", printenv.New, nil, ""},
		{"wc", wc.New, []string{"f.txt"}, ""},
		{"uname", uname.New, nil, ""},
		{"tty", tty.New, nil, ""},
		{"stat", stat.New, []string{"f.txt"}, ""},
		{"mktemp", mktemp.New, []string{"-u", "tmp.XXXXXX"}, ""},
		{"md5sum -c", md5sum.New, []string{"-c", "sums.md5"}, ""},
		{"tar -tf", tar.New, []string{"-tf", "a.tar"}, ""},
		{"tar -cf -", tar.New, []string{"-cf", "-", "f.txt"}, ""},
		{"unzip -l", unzip.New, []string{"-l", "a.zip"}, ""},
		{"unzip -p", unzip.New, []string{"-p", "a.zip"}, ""},
		{"cmp -v", cmp.New, []string{"-v"}, ""},
		{"gzip -h", gzip.New, []string{"-h"}, ""},
		{"zip -v", zip.New, []string{"-v"}, ""},
		{"csplit", csplit.New, []string{"f.txt", "2"}, ""},
		{"turtlebox --list", turtlebox.New, []string{"turtlebox", "--list"}, ""},
	}

	pipes := []struct {
		name string
		open func(t *testing.T) io.Writer
	}{
		{"os.Pipe", closedOSPipe},
		{"io.Pipe", closedIOPipe},
	}

	for _, pipe := range pipes {
		t.Run(pipe.name, func(t *testing.T) {
			t.Parallel()
			for _, prog := range programs {
				t.Run(prog.name, func(t *testing.T) {
					t.Parallel()
					var stderr bytes.Buffer
					wd := ""
					if prog.name == "pwd" {
						wd = t.TempDir()
					}
					rt := &coreutils.Runtime{
						Stdin:      strings.NewReader(prog.stdin),
						Stdout:     pipe.open(t),
						Stderr:     &stderr,
						FS:         baseFS(),
						WorkingDir: wd,
						Environ:    func() []string { return []string{"A=1"} },
						Clock:      func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) },
					}
					err := prog.new(rt).Run(t.Context(), prog.args...)
					if code := exitCode(t, err); code != sigpipeExit {
						t.Errorf("exit code = %d, want %d (err = %v, stderr = %q)", code, sigpipeExit, err, stderr.String())
					}
					if stderr.Len() != 0 {
						t.Errorf("stderr = %q, want empty", stderr.String())
					}
				})
			}
		})
	}
}

func TestRegularWriteErrorStillDiagnosed(t *testing.T) {
	t.Parallel()

	diskFull := errors.New("no space left on device")
	sample := "alpha 12345\n"
	baseFS := func() fsx.MemoryFS {
		return fsx.MemoryFS{"f.txt": {Data: []byte(sample)}}
	}

	tests := []struct {
		name       string
		new        coreutils.NewFunc
		args       []string
		stdin      string
		wantCode   int
		wantStderr string
	}{
		{"cat", cat.New, []string{"f.txt"}, "", 1, "cat: write error: no space left on device\n"},
		{"cat -n", cat.New, []string{"-n", "f.txt"}, "", 1, "cat: write error: no space left on device\n"},
		{"grep", grep.New, []string{"alpha", "f.txt"}, "", 2, "grep: write error: no space left on device\n"},
		{"sort", sort.New, []string{"f.txt"}, "", 2, "sort: write error: no space left on device\n"},
		{"nl", nl.New, []string{"f.txt"}, "", 1, "nl: write error: no space left on device\n"},
		{"tr", tr.New, []string{"a-z", "A-Z"}, sample, 1, "tr: write error: no space left on device\n"},
		{"pr", pr.New, []string{"f.txt"}, "", 1, "pr: write error: no space left on device\n"},
		{"md5sum", md5sum.New, []string{"f.txt"}, "", 1, "md5sum: write error: no space left on device\n"},
		{"seq", seq.New, []string{"1", "5"}, "", 1, "seq: write error: no space left on device\n"},
		{"sed", sed.New, []string{"-n", "p", "f.txt"}, "", 1, "sed: write error: no space left on device\n"},
		{"expr", expr.New, []string{"1", "+", "1"}, "", 3, "expr: write error: no space left on device\n"},
		{"dd", dd.New, []string{"if=f.txt"}, "", 1, "dd: error writing 'standard output': no space left on device\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var stderr bytes.Buffer
			rt := &coreutils.Runtime{
				Stdin:  strings.NewReader(tc.stdin),
				Stdout: failingWriter{err: diskFull},
				Stderr: &stderr,
				FS:     baseFS(),
			}
			err := tc.new(rt).Run(t.Context(), tc.args...)
			if code := exitCode(t, err); code != tc.wantCode {
				t.Errorf("exit code = %d, want %d (err = %v)", code, tc.wantCode, err)
			}
			if stderr.String() != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tc.wantStderr)
			}
		})
	}
}

func TestBrokenPipeStopsPromptly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		new  coreutils.NewFunc
		args []string
	}{
		{"cat", cat.New, nil},
		{"cat -n", cat.New, []string{"-n"}},
		{"grep prefiltered", grep.New, []string{"-n", "needle"}},
		{"grep line-by-line", grep.New, []string{"-n", ".*"}},
		{"grep max count with trailing context", grep.New, []string{"-m", "1", "-A", "2000", "needle"}},
		{"tr", tr.New, []string{"a-z", "A-Z"}},
		{"sed", sed.New, []string{"-n", "p"}},
		{"nl", nl.New, nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr, pw := io.Pipe()
			go func() {
				buf := make([]byte, 64)
				_, _ = pr.Read(buf)
				_ = pr.Close()
			}()

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			in := &infiniteReader{line: []byte("needle line for prompt stop test\n")}
			var stderr bytes.Buffer
			rt := &coreutils.Runtime{
				Stdin:  in,
				Stdout: pw,
				Stderr: &stderr,
			}
			err := tc.new(rt).Run(ctx, tc.args...)
			_ = pw.Close()

			if ctx.Err() != nil {
				t.Fatalf("timed out waiting for %s to stop on broken pipe", tc.name)
			}
			if code := exitCode(t, err); code != sigpipeExit {
				t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
			if got := in.reads.Load(); got > 2<<20 {
				t.Errorf("read %d bytes after broken pipe, expected prompt stop", got)
			}
		})
	}
}

func TestTeeBrokenPipeModesDirect(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		args          []string
		wantCode      int
		wantErrPrefix string
		wantFile      string
	}{
		{"default stops silently with 141", []string{"out.txt"}, sigpipeExit, "", ""},
		{"p writes around broken pipe", []string{"-p", "out.txt"}, 0, "", "hello\n"},
		{"warn-nopipe writes around broken pipe", []string{"--output-error=warn-nopipe", "out.txt"}, 0, "", "hello\n"},
		{"exit-nopipe writes around broken pipe", []string{"--output-error=exit-nopipe", "out.txt"}, 0, "", "hello\n"},
		{"warn diagnoses broken pipe and keeps writing", []string{"--output-error=warn", "out.txt"}, 1, "tee: standard output: ", "hello\n"},
		{"exit diagnoses broken pipe and stops", []string{"--output-error=exit", "out.txt"}, 1, "tee: standard output: ", ""},
	}

	pipes := []struct {
		name string
		open func(t *testing.T) io.Writer
	}{
		{"os.Pipe", closedOSPipe},
		{"io.Pipe", closedIOPipe},
	}

	for _, pipe := range pipes {
		t.Run(pipe.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range tests {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					fsys := fsx.MemoryFS{}
					var stderr bytes.Buffer
					rt := &coreutils.Runtime{
						Stdin:  strings.NewReader("hello\n"),
						Stdout: pipe.open(t),
						Stderr: &stderr,
						FS:     fsys,
					}
					err := tee.New(rt).Run(t.Context(), tc.args...)
					if code := exitCode(t, err); code != tc.wantCode {
						t.Errorf("exit code = %d, want %d (err = %v)", code, tc.wantCode, err)
					}
					switch {
					case tc.wantErrPrefix == "" && stderr.Len() != 0:
						t.Errorf("stderr = %q, want empty", stderr.String())
					case tc.wantErrPrefix != "" && !strings.HasPrefix(stderr.String(), tc.wantErrPrefix):
						t.Errorf("stderr = %q, want prefix %q", stderr.String(), tc.wantErrPrefix)
					}
					if got := string(fsys["out.txt"].Data); got != tc.wantFile {
						t.Errorf("out.txt = %q, want %q", got, tc.wantFile)
					}
				})
			}
		})
	}
}

func TestBrokenPipeEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("tr on empty stdin over closed io.Pipe exits 0", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdin:  strings.NewReader(""),
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
		}
		if err := tr.New(rt).Run(t.Context(), "a-z", "A-Z"); err != nil {
			t.Errorf("Run() error = %v, want nil (stderr = %q)", err, stderr.String())
		}
	})

	t.Run("find skips queued -exec {} + batches after broken pipe", func(t *testing.T) {
		t.Parallel()
		files := fsx.MemoryFS{}
		for i := range 2500 {
			name := "dir/entry-" + strings.Repeat("x", 20) + "-" + string(rune('a'+i%26)) + "-" + strings.Repeat("0", 4)
			name = name[:len(name)-4] + string([]byte{
				byte('0' + (i/1000)%10),
				byte('0' + (i/100)%10),
				byte('0' + (i/10)%10),
				byte('0' + i%10),
			})
			files[name] = &fsx.MemoryFile{}
		}
		var execCalls atomic.Int64
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
			FS:     files,
			Exec: func(_ context.Context, _ coreutils.ExecOpts) (int, error) {
				execCalls.Add(1)
				return 0, nil
			},
		}
		err := find.New(rt).Run(t.Context(), "dir", "-print", "-exec", "cmd", "{}", "+")
		if code := exitCode(t, err); code != sigpipeExit {
			t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := execCalls.Load(); got != 0 {
			t.Errorf("exec calls = %d, want 0 after broken pipe", got)
		}
	})

	t.Run("find skips -exec and -ok when buffered output breaks on flush", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			args []string
		}{
			{"small dir -exec +", []string{"dir", "-print", "-exec", "cmd", "{}", "+"}},
			{"small dir -exec ;", []string{"dir", "-print", "-exec", "cmd", "{}", ";"}},
			{"small dir -ok ;", []string{"dir", "-print", "-ok", "cmd", "{}", ";"}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				files := fsx.MemoryFS{
					"dir/a": &fsx.MemoryFile{},
					"dir/b": &fsx.MemoryFile{},
					"dir/c": &fsx.MemoryFile{},
				}
				var execCalls atomic.Int64
				var stderr bytes.Buffer
				rt := &coreutils.Runtime{
					Stdin:  strings.NewReader("y\ny\ny\n"),
					Stdout: closedIOPipe(t),
					Stderr: &stderr,
					FS:     files,
					Exec: func(_ context.Context, _ coreutils.ExecOpts) (int, error) {
						execCalls.Add(1)
						return 0, nil
					},
				}
				err := find.New(rt).Run(t.Context(), tc.args...)
				if code := exitCode(t, err); code != sigpipeExit {
					t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
				}
				if stderr.Len() != 0 {
					t.Errorf("stderr = %q, want empty", stderr.String())
				}
				if got := execCalls.Load(); got != 0 {
					t.Errorf("exec calls = %d, want 0 after broken pipe", got)
				}
			})
		}
	})

	t.Run("ls -R stops walking empty directories after broken pipe", func(t *testing.T) {
		t.Parallel()
		files := fsx.MemoryFS{}
		for i := range 3000 {
			dir := "root/d" + string([]byte{
				byte('0' + (i/1000)%10),
				byte('0' + (i/100)%10),
				byte('0' + (i/10)%10),
				byte('0' + i%10),
			})
			files[dir] = &fsx.MemoryFile{Mode: os.ModeDir | 0o755}
		}
		cfs := &countingFS{MemoryFS: files}
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
			FS:     cfs,
		}
		err := ls.New(rt).Run(t.Context(), "-R", "root")
		if code := exitCode(t, err); code != sigpipeExit {
			t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := cfs.readDirs.Load(); got >= 2500 {
			t.Errorf("ReadDir calls = %d, expected early stop well before 3000 dirs", got)
		}
	})

	t.Run("grep -r -l stops after broken pipe on stdin operand", func(t *testing.T) {
		t.Parallel()
		files := fsx.MemoryFS{
			"dir/a.txt": &fsx.MemoryFile{Data: []byte("match\n")},
		}
		cfs := &countingFS{MemoryFS: files}
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdin:  strings.NewReader("match\n"),
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
			FS:     cfs,
		}
		err := grep.New(rt).Run(t.Context(), "-r", "--line-buffered", "-l", "match", "-", "dir")
		if code := exitCode(t, err); code != sigpipeExit {
			t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := cfs.opens.Load() + cfs.readDirs.Load(); got != 0 {
			t.Errorf("fs visits = %d, want 0 after stdin broke pipe", got)
		}
	})

	t.Run("empty writes on closed io.Pipe exit 0", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			new  coreutils.NewFunc
			args []string
		}{
			{"echo -n", echo.New, []string{"-n"}},
			{"printf empty", printf.New, []string{""}},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var stderr bytes.Buffer
				rt := &coreutils.Runtime{
					Stdout: closedIOPipe(t),
					Stderr: &stderr,
				}
				if err := tc.new(rt).Run(t.Context(), tc.args...); err != nil {
					t.Errorf("Run() error = %v, want nil (stderr = %q)", err, stderr.String())
				}
			})
		}
	})

	t.Run("du stops walking after broken pipe", func(t *testing.T) {
		t.Parallel()
		files := fsx.MemoryFS{}
		for i := range 1500 {
			dir := fmt.Sprintf("root/directory-entry-%04d-0123456789/file.txt", i)
			files[dir] = &fsx.MemoryFile{Data: []byte("x")}
		}
		cfs := &countingFS{MemoryFS: files}
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
			FS:     cfs,
		}
		err := du.New(rt).Run(t.Context(), "root")
		if code := exitCode(t, err); code != sigpipeExit {
			t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := cfs.readDirs.Load(); got >= 1000 {
			t.Errorf("ReadDir calls = %d, expected early stop well before 1500 dirs", got)
		}
	})

	t.Run("md5sum -c stops hashing remaining files after broken pipe", func(t *testing.T) {
		t.Parallel()
		sum := md5.Sum([]byte("hello"))
		hexSum := hex.EncodeToString(sum[:])
		files := fsx.MemoryFS{}
		var list strings.Builder
		for i := range 100 {
			name := fmt.Sprintf("f%03d.txt", i)
			files[name] = &fsx.MemoryFile{Data: []byte("hello")}
			fmt.Fprintf(&list, "%s  %s\n", hexSum, name)
		}
		cfs := &countingFS{MemoryFS: files}
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdin:  strings.NewReader(list.String()),
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
			FS:     cfs,
		}
		err := md5sum.New(rt).Run(t.Context(), "-c", "-")
		if code := exitCode(t, err); code != sigpipeExit {
			t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := cfs.opens.Load(); got != 1 {
			t.Errorf("Open calls = %d, want 1 (stop after first broken write)", got)
		}
	})

	t.Run("tar -cf - stops archiving remaining files after broken pipe", func(t *testing.T) {
		t.Parallel()
		files := fsx.MemoryFS{}
		for i := range 100 {
			name := fmt.Sprintf("dir/f%03d.txt", i)
			files[name] = &fsx.MemoryFile{Data: []byte("hello")}
		}
		cfs := &countingFS{MemoryFS: files}
		var stderr bytes.Buffer
		rt := &coreutils.Runtime{
			Stdout: closedIOPipe(t),
			Stderr: &stderr,
			FS:     cfs,
		}
		err := tar.New(rt).Run(t.Context(), "-cf", "-", "dir")
		if code := exitCode(t, err); code != sigpipeExit {
			t.Errorf("exit code = %d, want %d (err = %v)", code, sigpipeExit, err)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q, want empty", stderr.String())
		}
		if got := cfs.opens.Load(); got > 1 {
			t.Errorf("Open calls = %d, expected stop at first broken write", got)
		}
	})
}

type countingFS struct {
	fsx.MemoryFS
	opens    atomic.Int64
	readDirs atomic.Int64
}

func (c *countingFS) Open(name string) (fs.File, error) {
	c.opens.Add(1)
	return c.MemoryFS.Open(name)
}

func (c *countingFS) ReadDir(name string) ([]fs.DirEntry, error) {
	c.readDirs.Add(1)
	return c.MemoryFS.ReadDir(name)
}
