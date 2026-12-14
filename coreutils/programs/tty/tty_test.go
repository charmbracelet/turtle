package tty

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
)

// newFor builds the utility, faking the terminal on standard input with the
// Runtime.Terminal hook when asked.
func newFor(terminal bool) coreutils.NewFunc {
	return func(rt *coreutils.Runtime) coreutils.Program {
		if terminal {
			rt.IsTerminal = func(fd int) bool { return fd == 0 }
		}
		return New(rt)
	}
}

// openDevNull opens the null device, closing it when the test ends.
func openDevNull(t *testing.T) *os.File {
	t.Helper()

	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

// openNameless opens a stream that carries no device name, standing for a
// terminal whose name can't be resolved.
func openNameless(t *testing.T) *os.File {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close(); r.Close() })
	return r
}

func TestRun(t *testing.T) {
	tests := []struct {
		testutil.Case
		terminal bool
	}{
		{
			Case: testutil.Case{
				Name:     "an in-memory input is not a terminal",
				Stdin:    strings.NewReader("x"),
				Want:     "not a tty\n",
				WantExit: 1,
			},
		},
		{
			Case: testutil.Case{
				Name:     "no stdin is not a terminal",
				Want:     "not a tty\n",
				WantExit: 1,
			},
		},
		{
			Case: testutil.Case{
				Name:     "-s suppresses the message",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"-s"},
				WantExit: 1,
			},
		},
		{
			Case: testutil.Case{
				Name:     "--silent suppresses the message",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"--silent"},
				WantExit: 1,
			},
		},
		{
			Case: testutil.Case{
				Name:     "--quiet suppresses the message",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"--quiet"},
				WantExit: 1,
			},
		},
		{
			Case: testutil.Case{
				Name:     "the terminal is reported by its name",
				Stdin:    openDevNull(t),
				Want:     "/dev/null\n",
				WantExit: 0,
				// A console has no recoverable name on Windows, where
				// the input is answered as not a terminal.
				WantWindows:     "not a tty\n",
				WantExitWindows: 1,
			},
			terminal: true,
		},
		{
			Case: testutil.Case{
				Name:     "-s with a named terminal exits successfully",
				Stdin:    openDevNull(t),
				Args:     []string{"-s"},
				WantExit: 0,
				// Without a name to report, Windows answers the same
				// as for no terminal at all.
				WantExitWindows: 1,
			},
			terminal: true,
		},
		{
			Case: testutil.Case{
				Name:     "-s does not look the name up",
				Stdin:    openNameless(t),
				Args:     []string{"-s"},
				WantExit: 0,
				// Windows has no terminal at all to report.
				WantExitWindows: 1,
			},
			terminal: true,
		},
		{
			Case: testutil.Case{
				Name:            "--quiet never fails for a missing name",
				Stdin:           openNameless(t),
				Args:            []string{"--quiet"},
				WantExit:        0,
				WantExitWindows: 1,
			},
			terminal: true,
		},
		{
			Case: testutil.Case{
				Name:     "a terminal with no name to report exits 4",
				Stdin:    strings.NewReader("x"),
				WantErr:  "tty: cannot determine terminal name\n",
				WantExit: 4,
				// On Windows this is the no-terminal answer instead
				// of an error.
				WantWindows:     "not a tty\n",
				WantExitWindows: 1,
			},
			terminal: true,
		},
		{
			Case: testutil.Case{
				Name:     "a file terminal with no name exits 4",
				Stdin:    openNameless(t),
				WantErr:  "tty: cannot determine terminal name\n",
				WantExit: 4,
				// On Windows this is the no-terminal answer instead
				// of an error.
				WantWindows:     "not a tty\n",
				WantExitWindows: 1,
			},
			terminal: true,
		},
		{
			Case: testutil.Case{
				Name:     "rejects an invalid option",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"-x"},
				WantErr:  "tty: invalid option -- 'x'\nTry 'tty --help' for more information.\n",
				WantExit: 2,
			},
		},
		{
			Case: testutil.Case{
				Name:     "rejects an unknown long option",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"--bogus"},
				WantErr:  "tty: unrecognized option '--bogus'\nTry 'tty --help' for more information.\n",
				WantExit: 2,
			},
		},
		{
			Case: testutil.Case{
				Name:     "rejects an operand",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"foo"},
				WantErr:  "tty: extra operand 'foo'\nTry 'tty --help' for more information.\n",
				WantExit: 2,
			},
		},
		{
			Case: testutil.Case{
				Name:     "-- alone ends the options",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"--"},
				Want:     "not a tty\n",
				WantExit: 1,
			},
		},
		{
			Case: testutil.Case{
				Name:     "-- keeps its followers as operands",
				Stdin:    strings.NewReader("x"),
				Args:     []string{"--", "-s"},
				WantErr:  "tty: extra operand '-s'\nTry 'tty --help' for more information.\n",
				WantExit: 2,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			testutil.Once(t, newFor(test.terminal), test.Case)
		})
	}
}

func TestLooksLikeTTY(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/dev/tty", true},
		{"/dev/ttys003", true},
		{"/dev/ttyS0", true},
		{"/dev/ptya0", true},
		{"/dev/pts/1", true},
		{"/dev/pts/", false},
		{"/dev/pts/1/x", false},
		{"/dev/fd/3", false},
		{"/dev/null", false},
		{"/dev/random", false},
		{"/tmp/tty", false},
		{"tty", false},
	}

	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			if got := looksLikeTTY(test.path); got != test.want {
				t.Errorf("looksLikeTTY(%q) = %v, want %v", test.path, got, test.want)
			}
		})
	}
}

func TestChooseTTYName(t *testing.T) {
	tests := []struct {
		name  string
		paths []string
		want  string
	}{
		{name: "no match"},
		{
			name:  "single alias kept",
			paths: []string{"/dev/null"},
			want:  "/dev/null",
		},
		{
			name:  "terminal name preferred",
			paths: []string{"/dev/fd/3", "/dev/ttys003", "/dev/null"},
			want:  "/dev/ttys003",
		},
		{
			name:  "first terminal wins",
			paths: []string{"/dev/pts/2", "/dev/ttyS0"},
			want:  "/dev/pts/2",
		},
		{
			name:  "first match without terminals",
			paths: []string{"/dev/term/a", "/dev/null"},
			want:  "/dev/term/a",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := chooseTTYName(test.paths); got != test.want {
				t.Errorf("chooseTTYName(%q) = %q, want %q", test.paths, got, test.want)
			}
		})
	}
}

func TestWriteError(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	rt := &coreutils.Runtime{
		Stdin:  strings.NewReader("x"),
		Stdout: &testutil.ErrorWriter{},
		Stderr: stderr,
	}

	err := New(rt).Run(t.Context())

	var exitErr *coreutils.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("Run() error = %v, want an ExitError", err)
	}
	if exitErr.Code != 3 {
		t.Errorf("Run() exit code = %d, want 3", exitErr.Code)
	}
	if stdout.String() != "" {
		t.Errorf("Run() stdout = %q, want empty", stdout.String())
	}
	if stderr.String() != "" {
		t.Errorf("Run() stderr = %q, want empty", stderr.String())
	}
}

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "tty", usage)
}

func TestCanceledContext(t *testing.T) {
	testutil.Cancelled(t, New, strings.NewReader("x"), nil)
}

// TestWindowsNeverTerminal pins the no-op Windows answer. It can only run
// where it's the host, so the Windows CI leg sees it.
func TestWindowsNeverTerminal(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the Windows resolver answers no terminal only on Windows")
	}
	rt := &coreutils.Runtime{
		Stdin:      openDevNull(t),
		Stdout:     &bytes.Buffer{},
		Stderr:     &bytes.Buffer{},
		IsTerminal: func(fd int) bool { return fd == 0 },
	}
	err := New(rt).Run(t.Context())
	if code := testutil.ExitCode(t, err); code != 1 {
		t.Errorf("Run() exit code = %d, want 1", code)
	}
}
