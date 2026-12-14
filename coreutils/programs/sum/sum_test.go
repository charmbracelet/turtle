package sum

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/coreutils/programs/cksum"
	"charm.land/turtle/fsx"
)

// The checksums and the counts in the cases below are the ones GNU coreutils
// 9.7 prints for these fixtures, whose sizes cover an exact multiple of the
// block of each algorithm and a partial one.
var files = fsx.MemoryFS{
	"abc.txt":   {Data: []byte("abc")},
	"bin.txt":   {Data: []byte("\x00\xff\x80abc")},
	"empty.txt": {Data: []byte("")},
	"hello.txt": {Data: []byte("hello")},
	"k1024.txt": {Data: []byte(strings.Repeat("a", 1024))},
	"k1025.txt": {Data: []byte(strings.Repeat("a", 1025))},
	"s512.txt":  {Data: []byte(strings.Repeat("a", 512))},
	"s513.txt":  {Data: []byte(strings.Repeat("a", 513))},
	"sub/1.txt": {Data: []byte("1\n")},
	"wide.txt":  {Data: []byte(strings.Repeat("\xff", 100000))},
}

func TestRunBSD(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the standard input without a name",
			Stdin: strings.NewReader("abc"),
			Want:  "16556     1\n",
		},
		{
			Name:  "an empty standard input",
			Stdin: strings.NewReader(""),
			Want:  "00000     0\n",
		},
		{
			Name:  "an explicit standard input keeps its dash",
			Stdin: strings.NewReader("abc"),
			Args:  []string{"-"},
			Want:  "16556     1 -\n",
		},
		{
			Name: "a file",
			FS:   files,
			Args: []string{"abc.txt"},
			Want: "16556     1 abc.txt\n",
		},
		{
			Name: "the checksum pads to five digits",
			FS:   files,
			Args: []string{"hello.txt"},
			Want: "08403     1 hello.txt\n",
		},
		{
			Name: "an empty file",
			FS:   files,
			Args: []string{"empty.txt"},
			Want: "00000     0 empty.txt\n",
		},
		{
			Name: "a binary file",
			FS:   files,
			Args: []string{"bin.txt"},
			Want: "12492     1 bin.txt\n",
		},
		{
			Name: "a file across the read chunks",
			FS:   files,
			Args: []string{"wide.txt"},
			Want: "65255    98 wide.txt\n",
		},
		{
			Name: "a file in a subdirectory",
			FS:   files,
			Args: []string{"sub/1.txt"},
			Want: "32802     1 sub/1.txt\n",
		},
		{
			Name: "several files",
			FS:   files,
			Args: []string{"abc.txt", "hello.txt", "s513.txt"},
			Want: "16556     1 abc.txt\n" +
				"08403     1 hello.txt\n" +
				"00065     1 s513.txt\n",
		},
		{
			Name:  "the standard input and the files together",
			Stdin: strings.NewReader("abc"),
			FS:    files,
			Args:  []string{"-", "abc.txt"},
			Want:  "16556     1 -\n16556     1 abc.txt\n",
		},
		{
			Name:  "the standard input read twice runs out",
			Stdin: strings.NewReader("abc"),
			Args:  []string{"-", "-"},
			Want:  "16556     1 -\n00000     0 -\n",
		},
		{
			Name: "-r asks for the default",
			FS:   files,
			Args: []string{"-r", "abc.txt"},
			Want: "16556     1 abc.txt\n",
		},
		{
			Name: "a file named like an option",
			FS:   files,
			Args: []string{"--", "abc.txt"},
			Want: "16556     1 abc.txt\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunBlocks(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "an exact multiple of a kilobyte is one block",
			FS:   files,
			Args: []string{"k1024.txt"},
			Want: "65409     1 k1024.txt\n",
		},
		{
			Name: "a byte over rounds up",
			FS:   files,
			Args: []string{"k1025.txt"},
			Want: "00033     2 k1025.txt\n",
		},
		{
			Name: "half a kilobyte still counts as a block",
			FS:   files,
			Args: []string{"s512.txt"},
			Want: "65473     1 s512.txt\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunSysV(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the standard input without a name",
			Stdin: strings.NewReader("abc"),
			Args:  []string{"-s"},
			Want:  "294 1\n",
		},
		{
			Name:  "an empty standard input",
			Stdin: strings.NewReader(""),
			Args:  []string{"-s"},
			Want:  "0 0\n",
		},
		{
			Name: "a file",
			FS:   files,
			Args: []string{"-s", "abc.txt"},
			Want: "294 1 abc.txt\n",
		},
		{
			Name: "--sysv stands for -s",
			FS:   files,
			Args: []string{"--sysv", "abc.txt"},
			Want: "294 1 abc.txt\n",
		},
		{
			Name: "the fields print without padding",
			FS:   files,
			Args: []string{"-s", "hello.txt"},
			Want: "532 1 hello.txt\n",
		},
		{
			Name: "an empty file",
			FS:   files,
			Args: []string{"-s", "empty.txt"},
			Want: "0 0 empty.txt\n",
		},
		{
			Name: "a binary file",
			FS:   files,
			Args: []string{"-s", "bin.txt"},
			Want: "677 1 bin.txt\n",
		},
		{
			Name: "a file across the read chunks",
			FS:   files,
			Args: []string{"-s", "wide.txt"},
			Want: "6885 196 wide.txt\n",
		},
		{
			Name: "several files",
			FS:   files,
			Args: []string{"-s", "abc.txt", "hello.txt", "sub/1.txt"},
			Want: "294 1 abc.txt\n532 1 hello.txt\n59 1 sub/1.txt\n",
		},
		{
			Name:  "the standard input read twice runs out",
			Stdin: strings.NewReader("abc"),
			Args:  []string{"-s", "-", "-"},
			Want:  "294 1 -\n0 0 -\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunSysVBlocks(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "an exact multiple of 512 bytes is one block",
			FS:   files,
			Args: []string{"-s", "s512.txt"},
			Want: "49664 1 s512.txt\n",
		},
		{
			Name: "a byte over rounds up",
			FS:   files,
			Args: []string{"-s", "s513.txt"},
			Want: "49761 2 s513.txt\n",
		},
		{
			Name: "a kilobyte makes two blocks",
			FS:   files,
			Args: []string{"-s", "k1024.txt"},
			Want: "33793 2 k1024.txt\n",
		},
		{
			Name: "a byte over a kilobyte makes three",
			FS:   files,
			Args: []string{"-s", "k1025.txt"},
			Want: "33890 3 k1025.txt\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunAlgorithmChoice(t *testing.T) {
	const bsdLine = "16556     1 abc.txt\n"
	const sysvLine = "294 1 abc.txt\n"

	tests := []testutil.Case{
		{
			Name: "-s selects System V",
			FS:   files,
			Args: []string{"-s", "abc.txt"},
			Want: sysvLine,
		},
		{
			Name: "-r after -s goes back to BSD",
			FS:   files,
			Args: []string{"-s", "-r", "abc.txt"},
			Want: bsdLine,
		},
		{
			Name: "-s after -r selects System V",
			FS:   files,
			Args: []string{"-r", "-s", "abc.txt"},
			Want: sysvLine,
		},
		{
			Name: "the last of a group decides",
			FS:   files,
			Args: []string{"-rs", "abc.txt"},
			Want: sysvLine,
		},
		{
			Name: "the last of a group decides, the other way",
			FS:   files,
			Args: []string{"-sr", "abc.txt"},
			Want: bsdLine,
		},
		{
			Name: "-s after --sysv selects System V",
			FS:   files,
			Args: []string{"--sysv", "-s", "abc.txt"},
			Want: sysvLine,
		},
		{
			Name: "the options are taken below the operands",
			FS:   files,
			Args: []string{"abc.txt", "-s"},
			Want: sysvLine,
		},
		{
			Name:  "-s also applies to the standard input",
			Stdin: strings.NewReader("abc"),
			Args:  []string{"-s"},
			Want:  "294 1\n",
		},
		{
			Name:     "-- ends the options",
			FS:       files,
			Args:     []string{"-s", "--", "-s"},
			WantErr:  "sum: -s: file does not exist\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunErrors(t *testing.T) {
	const hint = "Try 'sum --help' for more information.\n"

	tests := []testutil.Case{
		{
			Name:     "an invalid option",
			FS:       files,
			Args:     []string{"-x", "abc.txt"},
			WantErr:  "sum: invalid option -- 'x'\n" + hint,
			WantExit: 1,
		},
		{
			Name:     "an unknown long option",
			FS:       files,
			Args:     []string{"--bsd", "abc.txt"},
			WantErr:  "sum: unrecognized option '--bsd'\n" + hint,
			WantExit: 1,
		},
		{
			Name:     "a long option needs its whole name",
			FS:       files,
			Args:     []string{"--sys", "abc.txt"},
			WantErr:  "sum: unrecognized option '--sys'\n" + hint,
			WantExit: 1,
		},
		{
			Name:     "a flag given an argument",
			FS:       files,
			Args:     []string{"--sysv=1", "abc.txt"},
			WantErr:  "sum: option '--sysv=1' doesn't allow an argument\n" + hint,
			WantExit: 1,
		},
		{
			Name:     "a missing file",
			FS:       files,
			Args:     []string{"missing.txt"},
			WantErr:  "sum: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "the files after a missing one are still written",
			FS:       files,
			Args:     []string{"missing.txt", "abc.txt"},
			Want:     "16556     1 abc.txt\n",
			WantErr:  "sum: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "a missing file with the other algorithm",
			FS:       files,
			Args:     []string{"-s", "missing.txt"},
			WantErr:  "sum: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "a directory",
			FS:       files,
			Args:     []string{"sub"},
			WantErr:  "sum: sub: invalid argument\n",
			WantExit: 1,
		},
		{
			Name:     "an unreadable file",
			FS:       testutil.ReaderFS(testutil.ErrorReader{Err: errors.New("boom")}),
			Args:     []string{"abc.txt"},
			WantErr:  "sum: abc.txt: boom\n",
			WantExit: 1,
		},
		{
			Name:     "an unreadable file with the other algorithm",
			FS:       testutil.ReaderFS(testutil.ErrorReader{Err: errors.New("boom")}),
			Args:     []string{"-s", "abc.txt"},
			WantErr:  "sum: abc.txt: boom\n",
			WantExit: 1,
		},
		{
			Name:     "the standard input without one",
			Args:     []string{"-"},
			WantErr:  "sum: -: no standard input available\n",
			WantExit: 1,
		},
		{
			Name:     "no file system",
			Args:     []string{"abc.txt"},
			WantErr:  "sum: abc.txt: no file system available\n",
			WantExit: 1,
		},
		{
			Name:     "a read error on the standard input writes no line",
			Stdin:    testutil.ErrorReader{Err: errors.New("boom")},
			WantErr:  "sum: -: boom\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

// TestChecksumsMatchCksum keeps both algorithms in step with the ones cksum
// computes, which GNU documents as equivalent to sum -r and sum -s, lines and
// all.
func TestChecksumsMatchCksum(t *testing.T) {
	names := []string{"empty.txt", "abc.txt", "bin.txt", "s513.txt", "k1025.txt", "wide.txt"}

	for _, pair := range []struct {
		label   string
		sumArgs []string
		ckArgs  []string
	}{
		{"bsd", nil, []string{"-a", "bsd"}},
		{"sysv", []string{"-s"}, []string{"-a", "sysv"}},
	} {
		t.Run(pair.label, func(t *testing.T) {
			for _, name := range names {
				t.Run(name, func(t *testing.T) {
					got := output(t, New, append(pair.sumArgs, name)...)
					want := output(t, cksum.New, append(pair.ckArgs, name)...)
					if got != want {
						t.Errorf("sum %v = %q, want the cksum %v line %q",
							pair.sumArgs, got, pair.ckArgs, want)
					}
				})
			}
		})
	}
}

// output runs a utility over the test files and returns its standard output.
func output(t *testing.T, build coreutils.NewFunc, args ...string) string {
	t.Helper()

	stdout := &bytes.Buffer{}
	rt := &coreutils.Runtime{
		Stdout: stdout,
		Stderr: &bytes.Buffer{},
		FS:     files,
	}
	if err := build(rt).Run(t.Context(), args...); err != nil {
		t.Fatalf("Run(%v) error = %v", args, err)
	}
	return stdout.String()
}

// errCut ends an input which is known to be shorter than it looks, with
// io.EOF only in the chain of the error, so it is not the plain end of it.
var errCut = fmt.Errorf("input cut short: %w", io.EOF)

// cutReader hands out data and then fails with errCut, as the reader of an
// input cut short reports the last of the bytes it has.
type cutReader struct{ data string }

// Read implements io.Reader.
func (r cutReader) Read(p []byte) (int, error) {
	return copy(p, r.data), errCut
}

// TestRunTruncatedEOF keeps either algorithm from printing the checksum of an
// input which was not all read.
func TestRunTruncatedEOF(t *testing.T) {
	want := "sum: -: " + errCut.Error() + "\n"

	tests := []testutil.Case{
		{
			Name:     "bsd",
			Args:     []string{"-"},
			Stdin:    cutReader{data: "abc"},
			WantErr:  want,
			WantExit: 1,
		},
		{
			Name:     "sysv",
			Args:     []string{"-s", "-"},
			Stdin:    cutReader{data: "abc"},
			WantErr:  want,
			WantExit: 1,
		},
		{
			Name:     "bsd without a byte read",
			Args:     []string{"-"},
			Stdin:    cutReader{},
			WantErr:  want,
			WantExit: 1,
		},
		{
			Name:     "sysv without a byte read",
			Args:     []string{"-s", "-"},
			Stdin:    cutReader{},
			WantErr:  want,
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunIOErrors(t *testing.T) {
	t.Run("a write error", func(t *testing.T) {
		rt := &coreutils.Runtime{
			Stdin:  strings.NewReader("abc"),
			Stdout: testutil.ErrorWriter{Err: errors.New("boom")},
			Stderr: new(bytes.Buffer),
		}
		if code := testutil.ExitCode(t, New(rt).Run(t.Context())); code != 1 {
			t.Errorf("Run() exit code = %d, want 1", code)
		}
	})

	t.Run("a done context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		rt := &coreutils.Runtime{
			Stdin:  strings.NewReader("abc"),
			Stdout: new(bytes.Buffer),
			Stderr: new(bytes.Buffer),
		}
		if err := New(rt).Run(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want context.Canceled", err)
		}
	})
}

func TestRunCancelled(t *testing.T) {
	t.Run("the standard input", func(t *testing.T) {
		testutil.Cancelled(t, New, &testutil.CancelReader{}, nil, "-")
	})

	t.Run("a file", func(t *testing.T) {
		testutil.Cancelled(t, New, nil, files, "-s", "wide.txt")
	})
}

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "sum", usage)
}

func TestRunWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("backslashes are separators only on Windows")
	}

	testutil.Run(t, New, []testutil.Case{
		{
			Name: "a backslash operand reads the file and prints as given",
			FS:   files,
			Args: []string{`sub\1.txt`},
			Want: "32802     1 sub\\1.txt\n",
		},
		{
			Name: "the other algorithm names it the same way",
			FS:   files,
			Args: []string{"-s", `sub\1.txt`},
			Want: "59 1 sub\\1.txt\n",
		},
	})
}
