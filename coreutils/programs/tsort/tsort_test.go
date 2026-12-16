package tsort

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

// testFS holds the fixtures used by the tests:
//
//	graph.txt: the POSIX example pairs
//	chain.txt: "main parse_options", "main tail_file"
//	loop.txt:  "a b", "b c", "c a" (a cycle)
//	odd.txt:   "a b", "c" (an odd token count)
//	empty.txt: ""
//	"-w":      "x y" (a file named like an option)
//	sub/inner.txt: "b a"
func testFS() fsx.MemoryFS {
	return fsx.MemoryFS{
		"graph.txt":     {Data: []byte("a b c c d e\ng g\nf g e f\nh h\n")},
		"chain.txt":     {Data: []byte("main parse_options\nmain tail_file\n")},
		"loop.txt":      {Data: []byte("a b\nb c\nc a\n")},
		"odd.txt":       {Data: []byte("a b\nc\n")},
		"empty.txt":     {Data: []byte("")},
		"-w":            {Data: []byte("x y\n")},
		"sub/inner.txt": {Data: []byte("b a\n")},
	}
}

func TestRunStdin(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the POSIX example",
			Stdin: strings.NewReader("a b c c d e\ng g\nf g e f\nh h\n"),
			Want:  "a\nc\nd\nh\nb\ne\nf\ng\n",
		},
		{
			Name:  "the GNU example",
			Stdin: strings.NewReader("a b c\nd\ne f\nb c d e\n"),
			Want:  "a\nb\nc\nd\ne\nf\n",
		},
		{
			Name:  "a single pair",
			Stdin: strings.NewReader("a b\n"),
			Want:  "a\nb\n",
		},
		{
			Name:  "an identical pair only lists the item once",
			Stdin: strings.NewReader("a a\n"),
			Want:  "a\n",
		},
		{
			Name:  "disconnected nodes come in name order",
			Stdin: strings.NewReader("d c\nb a\n"),
			Want:  "b\nd\na\nc\n",
		},
		{
			Name:  "duplicate pairs are tolerated",
			Stdin: strings.NewReader("a b\na b\n"),
			Want:  "a\nb\n",
		},
		{
			Name:  "successors join in reverse record order",
			Stdin: strings.NewReader("main parse_options\nmain tail_file\n"),
			Want:  "main\ntail_file\nparse_options\n",
		},
		{
			Name:  "the tokens need not line up with the lines",
			Stdin: strings.NewReader(" a\nb\tc\nd "),
			Want:  "a\nc\nb\nd\n",
		},
		{
			Name:  "a carriage return is part of a token",
			Stdin: strings.NewReader("a b\rc\n"),
			Want:  "a\nb\rc\n",
		},
		{
			Name:  "a hash is an ordinary character, not a comment",
			Stdin: strings.NewReader("#a b\nc #d\n"),
			Want:  "#a\nc\nb\n#d\n",
		},
		{
			Name:  "empty input",
			Stdin: strings.NewReader(""),
			Want:  "",
		},
		{
			Name:  "separators only",
			Stdin: strings.NewReader(" \n\t \n"),
			Want:  "",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunFiles(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a file operand",
			FS:   testFS(),
			Args: []string{"graph.txt"},
			Want: "a\nc\nd\nh\nb\ne\nf\ng\n",
		},
		{
			Name:  "dash reads the standard input",
			Stdin: strings.NewReader("p q\n"),
			FS:    testFS(),
			Args:  []string{"-"},
			Want:  "p\nq\n",
		},
		{
			Name: "a file named like an option after a double dash",
			FS:   testFS(),
			Args: []string{"--", "-w"},
			Want: "x\ny\n",
		},
		{
			Name: "pathnames are resolved from the working directory",
			FS:   testFS(),
			Dir:  "sub",
			Args: []string{"inner.txt"},
			Want: "b\na\n",
		},
		{
			Name: "an empty file produces no output",
			FS:   testFS(),
			Args: []string{"empty.txt"},
			Want: "",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunCycle(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a whole cycle is broken and every item is still written",
			Stdin:    strings.NewReader("a b\nb c\nc a\n"),
			Want:     "a\nb\nc\n",
			WantErr:  "tsort: standard input: input contains a loop:\ntsort: a\ntsort: b\ntsort: c\n",
			WantExit: 1,
		},
		{
			Name:     "the sort resumes after the broken relation",
			Stdin:    strings.NewReader("a b\nb c\nc b\n"),
			Want:     "a\nb\nc\n",
			WantErr:  "tsort: standard input: input contains a loop:\ntsort: b\ntsort: c\n",
			WantExit: 1,
		},
		{
			// The reference case from the GNU regression tests.
			Name:     "a cycle between the successors of a node",
			Stdin:    strings.NewReader("t b\nt s\ns t\n"),
			Want:     "s\nt\nb\n",
			WantErr:  "tsort: standard input: input contains a loop:\ntsort: s\ntsort: t\n",
			WantExit: 1,
		},
		{
			Name:  "a cycle behind a long acyclic tail",
			Stdin: strings.NewReader("t1 t2\nt2 t3\nt3 t4\nt4 t5\nt5 t6\nt6 t7\nt7 c1\nc1 c2\nc2 c1\n"),
			Want:  "t1\nt2\nt3\nt4\nt5\nt6\nt7\nc1\nc2\n",
			WantErr: "tsort: standard input: input contains a loop:\n" +
				"tsort: c1\ntsort: c2\n",
			WantExit: 1,
		},
		{
			Name:  "overlapping cycles each lose one relation",
			Stdin: strings.NewReader("a b\nb a\na c\nc a\n"),
			Want:  "a\nc\nb\n",
			WantErr: "tsort: standard input: input contains a loop:\ntsort: a\ntsort: b\n" +
				"tsort: standard input: input contains a loop:\ntsort: a\ntsort: c\n",
			WantExit: 1,
		},
		{
			Name:  "an item below two cycles waits for both breaks",
			Stdin: strings.NewReader("a b\nb a\nc d\nd c\na e\nc e\n"),
			Want:  "a\nb\nc\ne\nd\n",
			WantErr: "tsort: standard input: input contains a loop:\ntsort: a\ntsort: b\n" +
				"tsort: standard input: input contains a loop:\ntsort: c\ntsort: d\n",
			WantExit: 1,
		},
		{
			Name:  "every cycle is reported with its own header",
			Stdin: strings.NewReader("e f\nf e\nc d\nd c\n"),
			Want:  "c\nd\ne\nf\n",
			WantErr: "tsort: standard input: input contains a loop:\ntsort: c\ntsort: d\n" +
				"tsort: standard input: input contains a loop:\ntsort: e\ntsort: f\n",
			WantExit: 1,
		},
		{
			Name:     "w counts one cycle as one",
			Stdin:    strings.NewReader("a b\nb a\n"),
			Args:     []string{"-w"},
			Want:     "a\nb\n",
			WantErr:  "tsort: standard input: input contains a loop:\ntsort: a\ntsort: b\n",
			WantExit: 1,
		},
		{
			Name:  "w exits with the number of cycles",
			Stdin: strings.NewReader("e f\nf e\nc d\nd c\n"),
			Args:  []string{"-w"},
			Want:  "c\nd\ne\nf\n",
			WantErr: "tsort: standard input: input contains a loop:\ntsort: c\ntsort: d\n" +
				"tsort: standard input: input contains a loop:\ntsort: e\ntsort: f\n",
			WantExit: 2,
		},
		{
			Name:     "a cycle in a file is labelled with it",
			FS:       testFS(),
			Args:     []string{"loop.txt"},
			Want:     "a\nb\nc\n",
			WantErr:  "tsort: loop.txt: input contains a loop:\ntsort: a\ntsort: b\ntsort: c\n",
			WantExit: 1,
		},
		{
			Name:     "a name with a blank is quoted on diagnostics",
			FS:       fsx.MemoryFS{"loop in.txt": {Data: []byte("a b\nb a\n")}},
			Args:     []string{"loop in.txt"},
			Want:     "a\nb\n",
			WantErr:  "tsort: 'loop in.txt': input contains a loop:\ntsort: a\ntsort: b\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

// TestRunCycleCap checks that many cycles still emit every item and report
// every loop, with the -w status held below the shell-reserved values.
func TestRunCycleCap(t *testing.T) {
	const n = maxCycles + 1

	var input strings.Builder
	var want, wantErr strings.Builder
	order := make([]string, n)
	for i := range order {
		order[i] = strconv.Itoa(i)
	}
	// The cycles are found in the name order of their first items.
	slices.Sort(order)
	for _, i := range order {
		fmt.Fprintf(&input, "c%s d%s\nd%s c%s\n", i, i, i, i)
		fmt.Fprintf(&want, "c%s\nd%s\n", i, i)
		fmt.Fprintf(&wantErr, "tsort: standard input: input contains a loop:\n"+
			"tsort: c%s\ntsort: d%s\n", i, i)
	}

	testutil.Run(t, New, []testutil.Case{
		{
			Name:     "w caps the count at the implementation maximum",
			Stdin:    strings.NewReader(input.String()),
			Args:     []string{"-w"},
			Want:     want.String(),
			WantErr:  wantErr.String(),
			WantExit: maxCycles,
		},
	})
}

func TestRunOddTokens(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a lone token on the standard input",
			Stdin:    strings.NewReader("a b\nc\n"),
			WantErr:  "tsort: standard input: input contains an odd number of tokens\n",
			WantExit: 1,
		},
		{
			Name:     "a lone token in a file",
			FS:       testFS(),
			Args:     []string{"odd.txt"},
			WantErr:  "tsort: odd.txt: input contains an odd number of tokens\n",
			WantExit: 1,
		},
		{
			Name:     "a single token",
			Stdin:    strings.NewReader("a\n"),
			WantErr:  "tsort: standard input: input contains an odd number of tokens\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunOptions(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "w without cycles exits with zero",
			Stdin: strings.NewReader("b a\n"),
			Args:  []string{"-w"},
			Want:  "b\na\n",
		},
		{
			Name: "w after the file",
			FS:   testFS(),
			Args: []string{"chain.txt", "-w"},
			Want: "main\ntail_file\nparse_options\n",
		},
		{
			Name:     "invalid option",
			Args:     []string{"-x"},
			WantErr:  "tsort: invalid option -- 'x'\nTry 'tsort --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "invalid option in a group",
			Args:     []string{"-wx"},
			WantErr:  "tsort: invalid option -- 'x'\nTry 'tsort --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "unknown long option",
			Args:     []string{"--foo"},
			WantErr:  "tsort: unrecognized option '--foo'\nTry 'tsort --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a second file is an extra operand",
			FS:       testFS(),
			Args:     []string{"graph.txt", "chain.txt"},
			WantErr:  "tsort: extra operand chain.txt\nTry 'tsort --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "an apostrophe in an extra operand is escaped",
			FS:       testFS(),
			Args:     []string{"graph.txt", "it's"},
			WantErr:  "tsort: extra operand 'it'\\''s'\nTry 'tsort --help' for more information.\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunErrors(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "missing file",
			FS:       testFS(),
			Args:     []string{"missing.txt"},
			WantErr:  "tsort: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "a missing file with blanks is quoted",
			FS:       testFS(),
			Args:     []string{"no such file.txt"},
			WantErr:  "tsort: 'no such file.txt': file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "a comma does not need quoting",
			FS:       testFS(),
			Args:     []string{"a,b.txt"},
			WantErr:  "tsort: a,b.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "a closing bracket does not need quoting",
			FS:       testFS(),
			Args:     []string{"a]b.txt"},
			WantErr:  "tsort: a]b.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "a leading equal sign is quoted",
			FS:       testFS(),
			Args:     []string{"=x.txt"},
			WantErr:  "tsort: '=x.txt': file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "directory operand fails the read",
			FS:       fsx.MemoryFS{"dir": {Mode: fs.ModeDir}},
			Args:     []string{"dir"},
			WantErr:  "tsort: dir: read error: invalid argument\n",
			WantExit: 1,
		},
		{
			Name:     "zero-length file name",
			FS:       testFS(),
			Args:     []string{""},
			WantErr:  "tsort: invalid zero-length file name\n",
			WantExit: 1,
		},
		{
			Name:     "file operand without a file system",
			Args:     []string{"graph.txt"},
			WantErr:  "tsort: graph.txt: no file system available\n",
			WantExit: 1,
		},
		{
			Name:     "no standard input",
			WantErr:  "tsort: standard input: no standard input available\n",
			WantExit: 1,
		},
		{
			Name:     "standard input read error",
			Stdin:    testutil.ErrorReader{Err: errors.New("read failed")},
			WantErr:  "tsort: standard input: read error: read failed\n",
			WantExit: 1,
		},
		{
			Name:     "a dash operand is also labeled as the standard input",
			Stdin:    testutil.ErrorReader{Err: errors.New("read failed")},
			Args:     []string{"-"},
			WantErr:  "tsort: standard input: read error: read failed\n",
			WantExit: 1,
		},
		{
			Name:     "file close error keeps the output already written",
			FS:       closeFS{fsx.MemoryFS{"data.txt": {Data: []byte("a b\n")}}},
			Args:     []string{"data.txt"},
			Want:     "a\nb\n",
			WantErr:  "tsort: data.txt: close failed\n",
			WantExit: 1,
		},
		{
			Name:     "a double dash stops the options",
			FS:       testFS(),
			Args:     []string{"--", "--help"},
			WantErr:  "tsort: --help: file does not exist\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

// closeFS fails every file close it hands out.
type closeFS struct {
	fsx.MemoryFS
}

func (f closeFS) Open(name string) (fs.File, error) {
	file, err := f.MemoryFS.Open(name)
	if err != nil {
		return nil, err
	}
	return badCloseFile{file}, nil
}

type badCloseFile struct {
	fs.File
}

func (f badCloseFile) Close() error {
	return errors.New("close failed")
}

func TestRunWriteError(t *testing.T) {
	writeErr := errors.New("write failed")

	stderr := new(bytes.Buffer)
	rt := &coreutils.Runtime{
		Stdin:  strings.NewReader("a b\n"),
		Stdout: testutil.ErrorWriter{Err: writeErr},
		Stderr: stderr,
	}
	err := New(rt).Run(t.Context())

	if code := testutil.ExitCode(t, err); code != 1 {
		t.Fatalf("Run() exit code = %d, want 1 (error = %v)", code, err)
	}
	if !errors.Is(err, writeErr) {
		t.Errorf("errors.Is(Run(), writeErr) = false, want true (error = %v)", err)
	}
	if got := stderr.String(); got != "tsort: write error: write failed\n" {
		t.Errorf("Run() stderr = %q, want %q", got, "tsort: write error: write failed\n")
	}
}

// TestRunWriteAndCloseError checks that a close failure on top of a write
// failure leaves the write error as the reported primary error, keeping
// both its diagnostic and its wrapped cause.
func TestRunWriteAndCloseError(t *testing.T) {
	writeErr := errors.New("write failed")

	stdout := testutil.ErrorWriter{Err: writeErr}
	stderr := new(bytes.Buffer)
	rt := &coreutils.Runtime{
		Stdout: stdout,
		Stderr: stderr,
		FS:     closeFS{fsx.MemoryFS{"data.txt": {Data: []byte("a b\n")}}},
	}
	err := New(rt).Run(t.Context(), "data.txt")

	if code := testutil.ExitCode(t, err); code != 1 {
		t.Fatalf("Run() exit code = %d, want 1 (error = %v)", code, err)
	}
	if !errors.Is(err, writeErr) {
		t.Errorf("errors.Is(Run(), writeErr) = false, want true (error = %v)", err)
	}
	if got := stderr.String(); got != "tsort: write error: write failed\n" {
		t.Errorf("Run() stderr = %q, want %q", got, "tsort: write error: write failed\n")
	}
}

func TestRunContext(t *testing.T) {
	t.Run("cancelled before running", func(t *testing.T) {
		testutil.Cancelled(t, New, strings.NewReader("a b\n"), nil)
	})

	t.Run("cancelled while reading the standard input", func(t *testing.T) {
		testutil.Cancelled(t, New, &testutil.CancelReader{}, nil)
	})

	t.Run("cancelled while reading a file", func(t *testing.T) {
		testutil.Cancelled(t, New, strings.NewReader(""), testFS(), "graph.txt")
	})

	t.Run("cancelled at the end of the input", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		stdout := &bytes.Buffer{}
		rt := &coreutils.Runtime{
			Stdin:  &eofReader{data: "z y\n", cancel: cancel},
			Stdout: stdout,
			Stderr: &bytes.Buffer{},
		}
		err := New(rt).Run(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v, want context.Canceled", err)
		}
		if got := stdout.String(); got != "" {
			t.Errorf("Run() stdout = %q, want empty", got)
		}
	})

	t.Run("cancelled during the sort", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		// Enough items to fill the output buffer more than once.
		const items = 20000
		var input strings.Builder
		for i := range items {
			fmt.Fprintf(&input, "a%05d a%05d\n", i, i+1)
		}
		w := &cancelWriter{cancel: cancel}
		rt := &coreutils.Runtime{
			Stdin:  strings.NewReader(input.String()),
			Stdout: w,
			Stderr: &bytes.Buffer{},
		}
		err := New(rt).Run(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run() error = %v, want context.Canceled", err)
		}
		if w.writes != 1 {
			t.Errorf("Run() wrote %d times, want it to stop after the first", w.writes)
		}
		if got := strings.Count(w.buf.String(), "\n"); got >= items {
			t.Errorf("Run() wrote %d items, want it to stop part way", got)
		}
	})
}

// eofReader hands its whole data to the first read, then cancels the
// context when the input is exhausted.
type eofReader struct {
	data   string
	sent   bool
	cancel context.CancelFunc
}

func (r *eofReader) Read(p []byte) (int, error) {
	if r.sent {
		r.cancel()
		return 0, io.EOF
	}
	r.sent = true
	return copy(p, r.data), nil
}

// cancelWriter buffers the output and cancels the context on the first
// write, simulating a cancellation while the sort is running.
type cancelWriter struct {
	buf    bytes.Buffer
	cancel context.CancelFunc
	writes int
}

func (w *cancelWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	w.writes++
	if w.writes == 1 {
		w.cancel()
	}
	return n, err
}

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "tsort", usage)
}
