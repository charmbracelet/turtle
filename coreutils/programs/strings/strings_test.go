package strings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/iotest"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/fsx"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		stdin    io.Reader
		files    fsx.MemoryFS
		want     string
		wantErr  string
		wantCode int
	}{
		{
			name:  "default minimum string length",
			stdin: bytes.NewBufferString("abc\nabcd\x00hello"),
			want:  "abcd\nhello\n",
		},
		{
			name:  "scan entire input with offsets",
			args:  []string{"-a", "-t", "x", "-n2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01abc\x00xy")}},
			want:  "1 abc\n5 xy\n",
		},
		{
			name:  "decimal offsets",
			args:  []string{"-td", "-n", "2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\ncd")}},
			want:  "1 ab\n4 cd\n",
		},
		{
			name:  "octal offsets",
			args:  []string{"-to", "-n", "2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\x00cd")}},
			want:  "1 ab\n4 cd\n",
		},
		{
			name:  "print-file-name prefix",
			args:  []string{"-f", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01abcd\x00hello")}},
			want:  "file: abcd\nfile: hello\n",
		},
		{
			name:  "print-file-name long option",
			args:  []string{"--print-file-name", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01abcd\x00hello")}},
			want:  "file: abcd\nfile: hello\n",
		},
		{
			name:  "print-file-name with offsets",
			args:  []string{"-f", "-t", "x", "-n2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\x00cd")}},
			want:  "file: 1 ab\nfile: 4 cd\n",
		},
		{
			name:  "print-file-name for each file",
			args:  []string{"-f", "-n2", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("ab")}, "b": {Data: []byte("cd")}},
			want:  "a: ab\nb: cd\n",
		},
		{
			name:  "no file name prefix without f with multiple files",
			args:  []string{"-n2", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("ab")}, "b": {Data: []byte("cd")}},
			want:  "ab\ncd\n",
		},
		{
			name:  "print-file-name on the standard input",
			args:  []string{"-f", "-n2"},
			stdin: bytes.NewBufferString("ab\x00cd"),
			want:  "-: ab\n-: cd\n",
		},
		{
			name:  "o option is an alias for t o",
			args:  []string{"-o", "-n2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\x00\x00\x00\x00\x00\x00cd")}},
			want:  "1 ab\n11 cd\n",
		},
		{
			name:  "t after o overrides it",
			args:  []string{"-o", "-td", "-n2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\x00\x00\x00\x00\x00\x00cd")}},
			want:  "1 ab\n9 cd\n",
		},
		{
			name:  "o after t overrides it",
			args:  []string{"-td", "-o", "-n2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\x00\x00\x00\x00\x00\x00cd")}},
			want:  "1 ab\n11 cd\n",
		},
		{
			name:  "grouped f and o",
			args:  []string{"-fo", "-n2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab\x00\x00\x00\x00\x00\x00cd")}},
			want:  "file: 1 ab\nfile: 11 cd\n",
		},
		{
			name:     "invalid minimum length",
			args:     []string{"-n0"},
			wantErr:  "strings: invalid minimum string length\nTry 'strings --help' for more information.\n",
			wantCode: 1,
		},
		{
			name:     "invalid offset format",
			args:     []string{"-tq"},
			wantErr:  "strings: invalid format type\nTry 'strings --help' for more information.\n",
			wantCode: 1,
		},
		{
			name:     "missing file",
			args:     []string{"missing"},
			files:    fsx.MemoryFS{},
			wantErr:  "strings: missing: file does not exist\n",
			wantCode: 1,
		},
		{
			name:     "continues after a missing operand",
			args:     []string{"missing", "file"},
			files:    fsx.MemoryFS{"file": {Data: []byte("\x01abcd")}},
			want:     "abcd\n",
			wantErr:  "strings: missing: file does not exist\n",
			wantCode: 1,
		},
		{
			name:     "continues after a directory operand",
			args:     []string{"dir", "file"},
			files:    fsx.MemoryFS{"dir/inner": {Data: []byte("x")}, "file": {Data: []byte("\x01abcd")}},
			want:     "abcd\n",
			wantErr:  "strings: dir: invalid argument\n",
			wantCode: 1,
		},
		{
			name:  "minimum length accepts leading blanks and plus",
			args:  []string{"-n", "  +4", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01abcd")}},
			want:  "abcd\n",
		},
		{
			name:  "minimum length accepts hexadecimal and octal prefixes",
			args:  []string{"-n", "0x4", "-n", "010", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("abcdefgh")}},
			want:  "abcdefgh\n",
		},
		{
			name:     "minimum length rejects trailing text",
			args:     []string{"-n", "4x"},
			wantErr:  "strings: invalid minimum string length\nTry 'strings --help' for more information.\n",
			wantCode: 1,
		},
		{
			name:     "minimum length rejects overflow",
			args:     []string{"-n", "4294967295"},
			wantErr:  "strings: invalid minimum string length\nTry 'strings --help' for more information.\n",
			wantCode: 1,
		},
		{
			name:  "long options",
			args:  []string{"--all", "--bytes=2", "--radix=x", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab")}},
			want:  "1 ab\n",
		},
		{
			name:  "long bytes takes a separate argument",
			args:  []string{"--bytes", "2", "-f", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab")}},
			want:  "file: ab\n",
		},
		{
			name:     "radix above 9 is rejected",
			args:     []string{"-t", "10"},
			wantErr:  "strings: invalid format type\nTry 'strings --help' for more information.\n",
			wantCode: 1,
		},
		{
			name:     "long radix above 9 is rejected",
			args:     []string{"--radix=10"},
			wantErr:  "strings: invalid format type\nTry 'strings --help' for more information.\n",
			wantCode: 1,
		},
		{
			name:  "repeated options keep the last value",
			args:  []string{"-n4", "-n2", "-t", "x", "-t", "d", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01\x02\x03\x04\x05\x06\x07\x08\x09\x0aABCD")}},
			want:  "10 ABCD\n",
		},
		{
			name:  "grouped options with an attached value",
			args:  []string{"-afn2", "file"},
			files: fsx.MemoryFS{"file": {Data: []byte("\x01ab")}},
			want:  "file: ab\n",
		},
		{
			name:  "explicit dash reads standard input",
			args:  []string{"-"},
			stdin: bytes.NewBufferString("\x01abcd"),
			want:  "abcd\n",
		},
		{
			name:  "double dash allows option-like operands",
			args:  []string{"-n2", "--", "-f"},
			files: fsx.MemoryFS{"-f": {Data: []byte("abcd")}},
			want:  "abcd\n",
		},
		{
			name:  "help after an operand",
			args:  []string{"file", "--help"},
			files: fsx.MemoryFS{"file": {Data: []byte("abcd")}},
			want:  usage,
		},
		{
			name:  "version after an operand",
			args:  []string{"file", "--version"},
			files: fsx.MemoryFS{"file": {Data: []byte("abcd")}},
			want:  "strings (charm.land/turtle/coreutils) " + coreutils.Version + "\nhttps://charm.land/turtle\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stdout := new(bytes.Buffer)
			stderr := new(bytes.Buffer)
			runtime := &coreutils.Runtime{Stdin: test.stdin, Stdout: stdout, Stderr: stderr, FS: test.files}
			err := New(runtime).Run(t.Context(), test.args...)
			code := 0
			if exitErr, ok := errors.AsType[*coreutils.ExitError](err); ok {
				code = exitErr.Code
			} else if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if code != test.wantCode {
				t.Errorf("Run() exit code = %d, want %d", code, test.wantCode)
			}
			if got := stdout.String(); got != test.want {
				t.Errorf("Run() stdout = %q, want %q", got, test.want)
			}
			if got := stderr.String(); got != test.wantErr {
				t.Errorf("Run() stderr = %q, want %q", got, test.wantErr)
			}
		})
	}
}

func TestRunCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	prog := New(&coreutils.Runtime{
		Stdin:  bytes.NewBufferString("input"),
		Stdout: io.Discard,
		Stderr: io.Discard,
	})
	if err := prog.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want context.Canceled", err)
	}
}

func TestHelpVersion(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		stdout := new(bytes.Buffer)
		stderr := new(bytes.Buffer)
		rt := &coreutils.Runtime{Stdout: stdout, Stderr: stderr}
		if err := New(rt).Run(t.Context(), "--help"); err != nil {
			t.Fatalf("Run() error = %v, want nil (exit status 0)", err)
		}
		if got, want := stdout.String(), usage; got != want {
			t.Errorf("Run() stdout = %q, want %q", got, want)
		}
	})

	t.Run("version", func(t *testing.T) {
		stdout := new(bytes.Buffer)
		stderr := new(bytes.Buffer)
		rt := &coreutils.Runtime{Stdout: stdout, Stderr: stderr}
		if err := New(rt).Run(t.Context(), "--version"); err != nil {
			t.Fatalf("Run() error = %v, want nil (exit status 0)", err)
		}
		want := "strings (charm.land/turtle/coreutils) " + coreutils.Version + "\nhttps://charm.land/turtle\n"
		if got := stdout.String(); got != want {
			t.Errorf("Run() stdout = %q, want %q", got, want)
		}
	})
}

// The input comes in blocks which may cut a run or a rune anywhere.
func TestScanBlocks(t *testing.T) {
	long := bytes.Repeat([]byte("x"), 70*1024)
	inputs := []struct {
		name string
		data []byte
	}{
		{name: "runs and controls", data: []byte("\x01abc\x00abcd\x02hello world\x03ab")},
		{name: "multibyte runes", data: []byte("\x00héllo\x00日本語です\x00ab\xffcd\x00€€€€")},
		{name: "invalid and replacement bytes", data: []byte("abcd\xef\xbf\xbdefgh\xe6\x97abcd\xf0")},
		{name: "input ends in a run", data: []byte("\x00abcdefgh")},
		{name: "input ends in a cut rune", data: []byte("abcdé\xc3")},
		{name: "run longer than a block", data: append(append([]byte("\x00"), long...), "\x00tail"...)},
	}
	readers := []struct {
		name string
		wrap func(io.Reader) io.Reader
	}{
		{name: "one byte", wrap: iotest.OneByteReader},
		{name: "half", wrap: iotest.HalfReader},
		{name: "data and error", wrap: iotest.DataErrReader},
	}
	for _, in := range inputs {
		for _, opts := range []options{{minLength: 4}, {minLength: 1, offset: 'x', printFileNames: true}, {minLength: 6, offset: 'd'}} {
			want := scanAll(t, bytes.NewReader(in.data), opts)
			for _, r := range readers {
				t.Run(fmt.Sprintf("%s/%s/%v", in.name, r.name, opts), func(t *testing.T) {
					if got := scanAll(t, r.wrap(bytes.NewReader(in.data)), opts); got != want {
						t.Errorf("output = %q, want %q", got, want)
					}
				})
			}
		}
	}
}

func scanAll(t *testing.T, r io.Reader, opts options) string {
	t.Helper()
	out := new(bytes.Buffer)
	w := output.Stdout(&coreutils.Runtime{Stdout: out}, "strings")
	if err := (&scanner{w: w, opts: opts, label: "f"}).copy(r); err != nil {
		t.Fatalf("copy() = %v", err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestScanReference(t *testing.T) {
	tests := []struct {
		name string
		data string
		opts options
		want string
	}{
		{name: "minimum counts runes", data: "\x00héé\x00ab", opts: options{minLength: 3}, want: "héé\n"},
		{name: "a run spanning the minimum keeps its offset", data: "\x00\x00abcdef", opts: options{minLength: 4, offset: 'o'}, want: "2 abcdef\n"},
		{name: "an encoded replacement character ends a run", data: "abcd\uFFFDefgh", opts: options{minLength: 4}, want: "abcd\nefgh\n"},
		{name: "a cut rune at the end is not printable", data: "abcd\xc3", opts: options{minLength: 4}, want: "abcd\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scanAll(t, iotest.OneByteReader(strings.NewReader(tt.data)), tt.opts); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRunWriteError(t *testing.T) {
	stderr := new(bytes.Buffer)
	rt := &coreutils.Runtime{Stdin: strings.NewReader("abcd\n"), Stdout: failWriter{}, Stderr: stderr}
	err := New(rt).Run(t.Context())
	if exitErr, ok := errors.AsType[*coreutils.ExitError](err); !ok || exitErr.Code != 1 {
		t.Errorf("Run() error = %v, want exit status 1", err)
	}
	if got, want := stderr.String(), "strings: write error: boom\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("boom") }

type denyOpenFS struct{ fsx.MemoryFS }

func (f denyOpenFS) Open(name string) (fs.File, error) {
	if name == "secret" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return f.MemoryFS.Open(name)
}

type closeFailFS struct {
	fsx.MemoryFS
	bad string
}

func (f closeFailFS) Open(name string) (fs.File, error) {
	file, err := f.MemoryFS.Open(name)
	if err != nil {
		return nil, err
	}
	return closeFailFile{File: file, fail: name == f.bad}, nil
}

type closeFailFile struct {
	fs.File
	fail bool
}

func (f closeFailFile) Close() error {
	if f.fail {
		return errors.New("close boom")
	}
	return f.File.Close()
}

func TestRunContinuesAfterPermissionAndCloseErrors(t *testing.T) {
	tests := []struct {
		name     string
		fsys     fsx.FS
		args     []string
		want     string
		wantErr  string
		wantCode int
	}{
		{
			name:     "permission denied on open",
			fsys:     denyOpenFS{MemoryFS: fsx.MemoryFS{"secret": {Data: []byte("\x01abcd")}, "ok": {Data: []byte("\x01efgh")}}},
			args:     []string{"secret", "ok"},
			want:     "efgh\n",
			wantErr:  "strings: secret: permission denied\n",
			wantCode: 1,
		},
		{
			name:     "close error",
			fsys:     closeFailFS{MemoryFS: fsx.MemoryFS{"a": {Data: []byte("\x01abcd")}, "b": {Data: []byte("\x01efgh")}}, bad: "a"},
			args:     []string{"a", "b"},
			want:     "abcd\nefgh\n",
			wantErr:  "strings: a: close boom\n",
			wantCode: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			stdout := new(bytes.Buffer)
			stderr := new(bytes.Buffer)
			rt := &coreutils.Runtime{Stdout: stdout, Stderr: stderr, FS: test.fsys}
			err := New(rt).Run(t.Context(), test.args...)
			code := 0
			if exitErr, ok := errors.AsType[*coreutils.ExitError](err); ok {
				code = exitErr.Code
			} else if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if code != test.wantCode {
				t.Errorf("Run() exit code = %d, want %d", code, test.wantCode)
			}
			if got := stdout.String(); got != test.want {
				t.Errorf("Run() stdout = %q, want %q", got, test.want)
			}
			if got := stderr.String(); got != test.wantErr {
				t.Errorf("Run() stderr = %q, want %q", got, test.wantErr)
			}
		})
	}
}

func TestASCIIPrint(t *testing.T) {
	for c := 0; c < 256; c++ {
		if got, want := asciiPrint[byte(c)], c >= ' ' && c < 0x7f; got != want {
			t.Errorf("asciiPrint[%d] = %v, want %v", c, got, want)
		}
	}
}

func TestScanASCIIRuns(t *testing.T) {
	tests := []struct {
		name string
		data string
		opts options
		want string
	}{
		{name: "one run crosses the minimum at once", data: "\x00abcdef", opts: options{minLength: 4, offset: 'x'}, want: "1 abcdef\n"},
		{name: "a run ends before a control byte", data: "abcd\x01efgh", opts: options{minLength: 4}, want: "abcd\nefgh\n"},
		{name: "an ASCII run joins a multibyte rune", data: "abc\u00e9", opts: options{minLength: 4}, want: "abc\u00e9\n"},
		{name: "an ASCII run before a multibyte run is held", data: "ab\x00\u00e9\u00e9\u00e9", opts: options{minLength: 3}, want: "\u00e9\u00e9\u00e9\n"},
		{name: "an ASCII run spans blocks", data: string(bytes.Repeat([]byte("a"), 70*1024)), opts: options{minLength: 4, offset: 'd', printFileNames: true}, want: "f: 0 " + string(bytes.Repeat([]byte("a"), 70*1024)) + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scanAll(t, iotest.HalfReader(strings.NewReader(tt.data)), tt.opts); got != tt.want {
				t.Errorf("output = %q, want %q", got, tt.want)
			}
		})
	}
}
