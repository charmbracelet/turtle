package b2sum

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

// The BLAKE2b digests of the inputs of the tests. helloDigest and the digests
// built on "hello\n" come from the known answers of the RFC 7693 test module;
// fooDigest, emptyDigest and bigDigest are of "foo\n", the empty input, and
// 200 bytes of "x".
const (
	helloDigest = "f60ce482e5cc1229f39d71313171a8d9f4ca3a87d066bf4b205effb528192a75" +
		"f14f3271e2c1a90e1de53f275b4d4793eef2f5e31ea90d2ce29d2e481c36435f"
	fooDigest = "d202d7951df2c4b711ca44b4bcc9d7b363fa4252127e058c1a910ec05b6cd038" +
		"d71cc21221c031c0359f993e746b07f5965cf8c5c3746a58337ad9ab65278e77"
	emptyDigest = "786a02f742015903c6c6fd852552d272912f4740e15847618a86e217f71f5419" +
		"d25e1031afee585313896444934eb04b903a685b1448b755d56f701afe9be2ce"
	bigDigest = "949668855c1886ab93efa9b12a4a9907dc8ecf4196b764e1e12f89d54070976c" +
		"a7fdb16a8286e05f37b76e5d1e6ae417b892034093a13e79afd45db041c4c609"
	hello256 = "93becc6e9882211c3ec3708c95bcd69baab7bb59c7f4bc84ce637b88a534b783"
	hello128 = "ea41b4de6c03f13a95758b28dd75693e"
	hello8   = "27"
	big256   = "7eb9c902d76f4876a0494066a9773bd4f8c0caf612f4683e352af66bc12af33e"
)

// testFS holds the files used by the tests:
//
//	hello.txt:      "hello\n"
//	foo.txt:        "foo\n"
//	empty.txt:      empty
//	big.txt:        200 bytes, longer than a block
//	we\nird.txt:    "hello\n", under a name holding a newline
//	cr\rname.txt:   "hello\n", under a name holding a carriage return
//	back\slash.txt: "hello\n", under a name holding a backslash
//	-c:             "hello\n", under a name which looks like an option
func testFS() fsx.MemoryFS {
	return fsx.MemoryFS{
		"hello.txt":      {Data: []byte("hello\n")},
		"foo.txt":        {Data: []byte("foo\n")},
		"empty.txt":      {},
		"big.txt":        {Data: bytes.Repeat([]byte("x"), 200)},
		"we\nird.txt":    {Data: []byte("hello\n")},
		"cr\rname.txt":   {Data: []byte("hello\n")},
		"-c":             {Data: []byte("hello\n")},
		`back\slash.txt`: {Data: []byte("hello\n")},
	}
}

func TestRun(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the digest of a file",
			FS:   testFS(),
			Args: []string{"hello.txt"},
			Want: helloDigest + "  hello.txt\n",
		},
		{
			Name:  "the digest of the standard input",
			Stdin: strings.NewReader("hello\n"),
			Want:  helloDigest + "  -\n",
		},
		{
			Name:  "the dash operand reads the standard input",
			Stdin: strings.NewReader("hello\n"),
			Args:  []string{"-"},
			Want:  helloDigest + "  -\n",
		},
		{
			Name: "several operands are all written, in order",
			FS:   testFS(),
			Args: []string{"foo.txt", "hello.txt", "empty.txt"},
			Want: fooDigest + "  foo.txt\n" +
				helloDigest + "  hello.txt\n" +
				emptyDigest + "  empty.txt\n",
		},
		{
			Name: "a file longer than a block",
			FS:   testFS(),
			Args: []string{"big.txt"},
			Want: bigDigest + "  big.txt\n",
		},
		{
			Name: "a file named like an option after a double dash",
			FS:   testFS(),
			Args: []string{"--", "-c"},
			Want: helloDigest + "  -c\n",
		},
		{
			Name: "binary mode",
			FS:   testFS(),
			Args: []string{"-b", "hello.txt"},
			Want: helloDigest + " *hello.txt\n",
		},
		{
			Name: "text mode is the default",
			FS:   testFS(),
			Args: []string{"-t", "hello.txt"},
			Want: helloDigest + "  hello.txt\n",
		},
		{
			Name: "a BSD style line",
			FS:   testFS(),
			Args: []string{"--tag", "hello.txt"},
			Want: "BLAKE2b (hello.txt) = " + helloDigest + "\n",
		},
		{
			Name: "zero ends the line with a NUL",
			FS:   testFS(),
			Args: []string{"-z", "hello.txt"},
			Want: helloDigest + "  hello.txt\x00",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunLength(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the default length is the full digest",
			FS:   testFS(),
			Args: []string{"hello.txt"},
			Want: helloDigest + "  hello.txt\n",
		},
		{
			Name: "the explicit default length",
			FS:   testFS(),
			Args: []string{"--length=512", "hello.txt"},
			Want: helloDigest + "  hello.txt\n",
		},
		{
			Name: "a truncated digest of 256 bits",
			FS:   testFS(),
			Args: []string{"--length=256", "hello.txt"},
			Want: hello256 + "  hello.txt\n",
		},
		{
			Name: "the long option with the value in the next argument",
			FS:   testFS(),
			Args: []string{"--length", "128", "hello.txt"},
			Want: hello128 + "  hello.txt\n",
		},
		{
			Name: "the short option with the value attached",
			FS:   testFS(),
			Args: []string{"-l8", "hello.txt"},
			Want: hello8 + "  hello.txt\n",
		},
		{
			Name: "the short option with the value in the next argument",
			FS:   testFS(),
			Args: []string{"-l", "256", "hello.txt"},
			Want: hello256 + "  hello.txt\n",
		},
		{
			Name: "a truncated digest of a file longer than a block",
			FS:   testFS(),
			Args: []string{"-l", "256", "big.txt"},
			Want: big256 + "  big.txt\n",
		},
		{
			Name: "the tag option with a truncated digest tells the length",
			FS:   testFS(),
			Args: []string{"--tag", "-l", "256", "hello.txt"},
			Want: "BLAKE2b-256 (hello.txt) = " + hello256 + "\n",
		},
		{
			Name: "a zero length asks for the default",
			FS:   testFS(),
			Args: []string{"--length=0", "hello.txt"},
			Want: helloDigest + "  hello.txt\n",
		},
		{
			Name: "a zero length keeps the tag without a suffix",
			FS:   testFS(),
			Args: []string{"--length=0", "--tag", "hello.txt"},
			Want: "BLAKE2b (hello.txt) = " + helloDigest + "\n",
		},
		{
			Name: "the maximum length keeps the tag without a suffix",
			FS:   testFS(),
			Args: []string{"--length=512", "--tag", "hello.txt"},
			Want: "BLAKE2b (hello.txt) = " + helloDigest + "\n",
		},
		{
			Name: "the smallest length",
			FS:   testFS(),
			Args: []string{"-l", "8", "big.txt"},
			Want: "a6  big.txt\n",
		},
		{
			Name: "a zero length after another one restores the default",
			FS:   testFS(),
			Args: []string{"-l", "256", "-l", "0", "hello.txt"},
			Want: helloDigest + "  hello.txt\n",
		},
		{
			Name: "a zero length after another one clears the tag suffix",
			FS:   testFS(),
			Args: []string{"-l", "256", "-l", "0", "--tag", "hello.txt"},
			Want: "BLAKE2b (hello.txt) = " + helloDigest + "\n",
		},
		{
			Name: "a length given after a zero one wins",
			FS:   testFS(),
			Args: []string{"--length=0", "-l", "256", "hello.txt"},
			Want: hello256 + "  hello.txt\n",
		},
		{
			Name: "the last of the repeated lengths wins",
			FS:   testFS(),
			Args: []string{"-l", "128", "--length", "256", "hello.txt"},
			Want: hello256 + "  hello.txt\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunInvalidLength(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a length which isn't a multiple of eight",
			FS:       testFS(),
			Args:     []string{"--length=7", "hello.txt"},
			WantErr:  "b2sum: invalid number of bits: '7'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a length above the maximum",
			FS:       testFS(),
			Args:     []string{"-l", "513", "hello.txt"},
			WantErr:  "b2sum: invalid number of bits: '513'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a negative length",
			FS:       testFS(),
			Args:     []string{"--length=-8", "hello.txt"},
			WantErr:  "b2sum: invalid number of bits: '-8'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a length which isn't a number",
			FS:       testFS(),
			Args:     []string{"-l", "abc", "hello.txt"},
			WantErr:  "b2sum: invalid number of bits: 'abc'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "an empty length",
			FS:       testFS(),
			Args:     []string{"--length=", "hello.txt"},
			WantErr:  "b2sum: invalid number of bits: ''\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a length without its value",
			FS:       testFS(),
			Args:     []string{"hello.txt", "-l"},
			WantErr:  "b2sum: option requires an argument -- 'l'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunEscapedNames(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a file name holding a newline is escaped",
			FS:   testFS(),
			Args: []string{"we\nird.txt"},
			Want: `\` + helloDigest + `  we\nird.txt` + "\n",
		},
		{
			Name: "the tag line is escaped as a whole",
			FS:   testFS(),
			Args: []string{"--tag", "we\nird.txt"},
			Want: `\BLAKE2b (we\nird.txt) = ` + helloDigest + "\n",
		},
		{
			Name: "zero disables the escaping",
			FS:   testFS(),
			Args: []string{"-z", "we\nird.txt"},
			Want: helloDigest + "  we\nird.txt\x00",
		},
		{
			Name: "a file name holding a carriage return is escaped",
			FS:   testFS(),
			Args: []string{"cr\rname.txt"},
			Want: `\` + helloDigest + `  cr\rname.txt` + "\n",
		},
	}

	testutil.Run(t, New, tests)

	t.Run("a file name holding a backslash is escaped", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skipf("not supported on %s", "windows")
		}
		testutil.Once(t, New, testutil.Case{
			FS:   testFS(),
			Args: []string{`back\slash.txt`},
			Want: `\` + helloDigest + `  back\\slash.txt` + "\n",
		})
	})
}

func TestRunErrors(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a file which isn't there",
			FS:       testFS(),
			Args:     []string{"missing.txt"},
			WantErr:  "b2sum: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "the other operands are still written",
			FS:       testFS(),
			Args:     []string{"missing.txt", "hello.txt"},
			Want:     helloDigest + "  hello.txt\n",
			WantErr:  "b2sum: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "no standard input to read",
			WantErr:  "b2sum: -: no standard input available\n",
			WantExit: 1,
		},
		{
			Name:     "no file system to read from",
			Args:     []string{"hello.txt"},
			WantErr:  "b2sum: hello.txt: no file system available\n",
			WantExit: 1,
		},
		{
			Name:     "the standard input which can't be read",
			Stdin:    testutil.ErrorReader{},
			WantErr:  "b2sum: -: boom\n",
			WantExit: 1,
		},
		{
			Name:     "an option which isn't taken",
			FS:       testFS(),
			Args:     []string{"-q", "hello.txt"},
			WantErr:  "b2sum: invalid option -- 'q'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a long option of another utility",
			FS:       testFS(),
			Args:     []string{"--raw", "hello.txt"},
			WantErr:  "b2sum: unrecognized option '--raw'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a long option given a value",
			FS:       testFS(),
			Args:     []string{"--tag=1", "hello.txt"},
			WantErr:  "b2sum: option '--tag=1' doesn't allow an argument\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "the key option, which GNU's b2sum doesn't have",
			FS:       testFS(),
			Args:     []string{"--key=616263", "hello.txt"},
			WantErr:  "b2sum: unrecognized option '--key=616263'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "the key option in its next-argument form",
			FS:       testFS(),
			Args:     []string{"--key", "616263", "hello.txt"},
			WantErr:  "b2sum: unrecognized option '--key'\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)

	t.Run("a failing standard output", func(t *testing.T) {
		rt := &coreutils.Runtime{
			Stdout: testutil.ErrorWriter{},
			Stderr: new(bytes.Buffer),
			FS:     testFS(),
		}
		err := New(rt).Run(t.Context(), "hello.txt")
		if code := testutil.ExitCode(t, err); code != 1 {
			t.Errorf("Run() exit code = %d, want 1 (error = %v)", code, err)
		}
		if got, want := rt.Stderr.(*bytes.Buffer).String(), "b2sum: write error: boom\n"; got != want {
			t.Errorf("Run() stderr = %q, want %q", got, want)
		}
	})
}

func TestRunOptionConflicts(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "zero while verifying",
			Args:     []string{"-z", "-c", "sums.txt"},
			WantErr:  "b2sum: the --zero option is not supported when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "tag while verifying",
			Args:     []string{"--tag", "-c", "sums.txt"},
			WantErr:  "b2sum: the --tag option is meaningless when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "binary while verifying",
			Args:     []string{"-b", "-c", "sums.txt"},
			WantErr:  "b2sum: the --binary and --text options are meaningless when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "text while verifying",
			Args:     []string{"-c", "-t", "sums.txt"},
			WantErr:  "b2sum: the --binary and --text options are meaningless when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "ignore-missing without verifying",
			Args:     []string{"--ignore-missing", "hello.txt"},
			WantErr:  "b2sum: the --ignore-missing option is meaningful only when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "status without verifying",
			Args:     []string{"--status", "hello.txt"},
			WantErr:  "b2sum: the --status option is meaningful only when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "warn without verifying",
			Args:     []string{"-w", "hello.txt"},
			WantErr:  "b2sum: the --warn option is meaningful only when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "quiet without verifying",
			Args:     []string{"--quiet", "hello.txt"},
			WantErr:  "b2sum: the --quiet option is meaningful only when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "strict without verifying",
			Args:     []string{"--strict", "hello.txt"},
			WantErr:  "b2sum: the --strict option is meaningful only when verifying checksums\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "tagging in text mode",
			Args:     []string{"--tag", "-t", "hello.txt"},
			WantErr:  "b2sum: --tag does not support --text mode\nTry 'b2sum --help' for more information.\n",
			WantExit: 2,
		},
	}

	testutil.Run(t, New, tests)
}

func TestHelpVersion(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
		rt := &coreutils.Runtime{Stdout: stdout, Stderr: stderr}
		if err := New(rt).Run(t.Context(), "--help"); err != nil {
			t.Fatalf("Run() error = %v, want nil (exit status 0)", err)
		}
		if got := stderr.String(); got != "" {
			t.Errorf("Run() stderr = %q, want empty", got)
		}
		if got := stdout.String(); got != usage {
			t.Errorf("Run() stdout = %q, want %q", got, usage)
		}
	})

	t.Run("version", func(t *testing.T) {
		stdout, stderr := new(bytes.Buffer), new(bytes.Buffer)
		rt := &coreutils.Runtime{Stdout: stdout, Stderr: stderr}
		if err := New(rt).Run(t.Context(), "--version"); err != nil {
			t.Fatalf("Run() error = %v, want nil (exit status 0)", err)
		}
		if got := stderr.String(); got != "" {
			t.Errorf("Run() stderr = %q, want empty", got)
		}
		want := "b2sum (charm.land/turtle/coreutils) " + coreutils.Version +
			"\nhttps://charm.land/turtle\n"
		if got := stdout.String(); got != want {
			t.Errorf("Run() stdout = %q, want %q", got, want)
		}
	})
}

func TestRunContext(t *testing.T) {
	t.Run("a context which is already done", func(t *testing.T) {
		testutil.Cancelled(t, New, strings.NewReader("hello\n"), testFS())
	})

	t.Run("a context which is done while reading", func(t *testing.T) {
		testutil.Cancelled(t, New, &testutil.CancelReader{Data: []byte("hello")}, testFS())
	})

	t.Run("a context which is done while verifying", func(t *testing.T) {
		testutil.Cancelled(t, New, &testutil.CancelReader{Data: []byte("hello")}, testFS(), "-c")
	})
}
