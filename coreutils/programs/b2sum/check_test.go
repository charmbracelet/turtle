package b2sum

import (
	"bytes"
	"io/fs"
	"runtime"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

// checksumLine builds a checksum line as the utility writes it, with the
// character which tells the text mode.
func checksumLine(digest, name string) string {
	return digest + "  " + name
}

// taggedLine builds a checksum line as the utility writes it with --tag.
func taggedLine(digest, name string) string {
	return "BLAKE2b (" + name + ") = " + digest
}

// testFiles returns the fixtures of testFS with the given extra files.
func testFiles(extra map[string]string) fsx.MemoryFS {
	files := testFS()
	for name, data := range extra {
		files[name] = &fsx.MemoryFile{Data: []byte(data)}
	}
	return files
}

// sumsFS returns the fixtures with a checksum file named "sums.txt" holding the
// given lines.
func sumsFS(lines ...string) fsx.MemoryFS {
	return testFiles(map[string]string{
		"sums.txt": strings.Join(lines, "\n") + "\n",
	})
}

// unreadableFS holds the fixtures with a checksum line naming blocked.txt, an
// entry the memory file system opens but refuses to read.
func unreadableFS() fsx.MemoryFS {
	files := sumsFS(checksumLine(helloDigest, "blocked.txt"))
	files["blocked.txt"] = &fsx.MemoryFile{Mode: fs.ModeDir | 0o555}
	return files
}

func TestRunCheck(t *testing.T) {
	good := checksumLine(helloDigest, "hello.txt")

	tests := []testutil.Case{
		{
			Name: "a matching checksum",
			FS:   sumsFS(good),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "the long check option",
			FS:   sumsFS(good),
			Args: []string{"--check", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a checksum which doesn't match",
			FS:       sumsFS(checksumLine(fooDigest, "hello.txt")),
			Args:     []string{"-c", "sums.txt"},
			Want:     "hello.txt: FAILED\n",
			WantErr:  "b2sum: WARNING: 1 computed checksum did NOT match\n",
			WantExit: 1,
		},
		{
			Name: "several mismatches are told in the plural",
			FS: sumsFS(
				checksumLine(fooDigest, "hello.txt"),
				checksumLine(helloDigest, "foo.txt"),
			),
			Args:     []string{"-c", "sums.txt"},
			Want:     "hello.txt: FAILED\nfoo.txt: FAILED\n",
			WantErr:  "b2sum: WARNING: 2 computed checksums did NOT match\n",
			WantExit: 1,
		},
		{
			Name: "a file which isn't there",
			FS:   sumsFS(checksumLine(helloDigest, "missing.txt")),
			Args: []string{"-c", "sums.txt"},
			Want: "missing.txt: FAILED open or read\n",
			WantErr: "b2sum: missing.txt: file does not exist\n" +
				"b2sum: WARNING: 1 listed file could not be read\n",
			WantExit: 1,
		},
		{
			Name:     "a file with no checksum lines",
			FS:       sumsFS("not a checksum"),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a file holding only blank lines and comments",
			FS:       sumsFS("# written by b2sum", ""),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:    "improperly formatted lines don't fail the run",
			FS:      sumsFS(good, "junk"),
			Args:    []string{"-c", "sums.txt"},
			Want:    "hello.txt: OK\n",
			WantErr: "b2sum: WARNING: 1 line is improperly formatted\n",
		},
		{
			Name: "warn tells which line is bad",
			FS:   sumsFS(good, "junk"),
			Args: []string{"-c", "-w", "sums.txt"},
			Want: "hello.txt: OK\n",
			WantErr: "b2sum: sums.txt: 2: improperly formatted BLAKE2b checksum line\n" +
				"b2sum: WARNING: 1 line is improperly formatted\n",
		},
		{
			Name:     "strict fails on a bad line",
			FS:       sumsFS(good, "junk"),
			Args:     []string{"-c", "--strict", "sums.txt"},
			Want:     "hello.txt: OK\n",
			WantErr:  "b2sum: WARNING: 1 line is improperly formatted\n",
			WantExit: 1,
		},
		{
			Name:     "status holds everything back",
			FS:       sumsFS(checksumLine(fooDigest, "hello.txt")),
			Args:     []string{"-c", "--status", "sums.txt"},
			WantExit: 1,
		},
		{
			Name: "status with a matching checksum",
			FS:   sumsFS(good),
			Args: []string{"-c", "--status", "sums.txt"},
		},
		{
			Name:     "quiet hides the OK lines",
			FS:       sumsFS(good, checksumLine(helloDigest, "foo.txt")),
			Args:     []string{"-c", "--quiet", "sums.txt"},
			Want:     "foo.txt: FAILED\n",
			WantErr:  "b2sum: WARNING: 1 computed checksum did NOT match\n",
			WantExit: 1,
		},
		{
			Name: "ignore-missing skips a file which isn't there",
			FS:   sumsFS(checksumLine(helloDigest, "missing.txt"), good),
			Args: []string{"-c", "--ignore-missing", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "ignore-missing fails when nothing was verified",
			FS:       sumsFS(checksumLine(helloDigest, "missing.txt")),
			Args:     []string{"-c", "--ignore-missing", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no file was verified\n",
			WantExit: 1,
		},
		{
			Name:     "a checksum file which isn't there",
			FS:       testFS(),
			Args:     []string{"-c", "missing.txt"},
			WantErr:  "b2sum: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name: "several checksum files are all read",
			FS: testFiles(map[string]string{
				"sums.txt":  good + "\n",
				"sums2.txt": good + "\n",
			}),
			Args: []string{"-c", "sums.txt", "sums2.txt"},
			Want: "hello.txt: OK\nhello.txt: OK\n",
		},
		{
			Name:     "the last line may come without a newline",
			FS:       testFiles(map[string]string{"sums.txt": good}),
			Args:     []string{"-c", "sums.txt"},
			Want:     "hello.txt: OK\n",
			WantExit: 0,
		},
		{
			Name:  "the checksum lines of the standard input",
			Stdin: strings.NewReader(good + "\n"),
			FS:    testFS(),
			Args:  []string{"-c"},
			Want:  "hello.txt: OK\n",
		},
		{
			Name: "the length is ignored when verifying",
			FS:   sumsFS(good),
			Args: []string{"-c", "--length=256", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a checksum file which can't be read",
			Stdin:    testutil.ErrorReader{},
			Args:     []string{"-c"},
			WantErr:  "b2sum: standard input: read error: boom\n",
			WantExit: 1,
		},
		{
			Name: "a listed file which can't be read",
			FS:   unreadableFS(),
			Args: []string{"-c", "sums.txt"},
			Want: "blocked.txt: FAILED open or read\n",
			WantErr: "b2sum: blocked.txt: invalid argument\n" +
				"b2sum: WARNING: 1 listed file could not be read\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunCheckLineFormats(t *testing.T) {
	good := checksumLine(helloDigest, "hello.txt")

	tests := []testutil.Case{
		{
			Name: "a line of the standard input format",
			FS:   sumsFS(helloDigest + " hello.txt"),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a binary mode line",
			FS:   sumsFS(helloDigest + " *hello.txt"),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a BSD style line",
			FS:   sumsFS(taggedLine(helloDigest, "hello.txt")),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a BSD style line written without blanks",
			FS:   sumsFS("BLAKE2b(hello.txt)=" + helloDigest),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a BSD style line of another algorithm",
			FS:       sumsFS("MD5 (hello.txt) = " + hello8),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name: "an uppercase digest",
			FS:   sumsFS(strings.ToUpper(helloDigest) + "  hello.txt"),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a digest truncated to 256 bits",
			FS:   sumsFS(checksumLine(hello256, "hello.txt")),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a digest truncated to a byte",
			FS:   sumsFS(checksumLine(hello8, "hello.txt")),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a tagged line truncated without the suffix is refused",
			FS:       sumsFS(taggedLine(hello256, "hello.txt")),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name: "lines of different lengths in one file",
			FS: sumsFS(
				checksumLine(helloDigest, "hello.txt"),
				checksumLine(fooDigest, "foo.txt"),
				checksumLine(hello128, "hello.txt"),
			),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\nfoo.txt: OK\nhello.txt: OK\n",
		},
		{
			Name:     "a digest in an odd number of characters",
			FS:       sumsFS(hello256[:63] + "  hello.txt"),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a digest longer than the full one",
			FS:       sumsFS(strings.Repeat("0", 130) + "  hello.txt"),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a truncated digest which doesn't match",
			FS:       sumsFS(checksumLine(hello128[:len(hello128)-1]+"0", "hello.txt")),
			Args:     []string{"-c", "sums.txt"},
			Want:     "hello.txt: FAILED\n",
			WantErr:  "b2sum: WARNING: 1 computed checksum did NOT match\n",
			WantExit: 1,
		},
		{
			Name:     "a digest which isn't hexadecimal",
			FS:       sumsFS(strings.Repeat("z", len(helloDigest)) + "  hello.txt"),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name: "CRLF line endings",
			FS:   testFiles(map[string]string{"sums.txt": good + "\r\n"}),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "an escaped file name",
			FS:   sumsFS(`\` + helloDigest + `  we\nird.txt`),
			Args: []string{"-c", "sums.txt"},
			Want: "we\nird.txt: OK\n",
		},
		{
			Name: "a BSD style line with an escaped file name",
			FS:   sumsFS(`\BLAKE2b (we\nird.txt) = ` + helloDigest),
			Args: []string{"-c", "sums.txt"},
			Want: "we\nird.txt: OK\n",
		},
		{
			Name:     "an unknown escape sequence",
			FS:       sumsFS(`\` + helloDigest + `  we\qird.txt`),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a file name ending with a backslash",
			FS:       sumsFS(`\` + helloDigest + `  broken\`),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name: "a line with a one character file name",
			FS:   sumsFS(helloDigest + " x"),
			Args: []string{"-c", "sums.txt"},
			Want: "x: FAILED open or read\n",
			WantErr: "b2sum: x: file does not exist\n" +
				"b2sum: WARNING: 1 listed file could not be read\n",
			WantExit: 1,
		},
		{
			Name:     "the standard input can't hold a dash file name",
			Stdin:    strings.NewReader(helloDigest + "  -\n"),
			Args:     []string{"-c"},
			WantErr:  "b2sum: standard input: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name: "a tagged line with the length suffix of the utility",
			FS:   sumsFS("BLAKE2b-256 (hello.txt) = " + hello256),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name: "a tagged line with the suffix written without blanks",
			FS:   sumsFS("BLAKE2b-8(hello.txt)=" + hello8),
			Args: []string{"-c", "sums.txt"},
			Want: "hello.txt: OK\n",
		},
		{
			Name:     "a tagged line whose suffix disagrees with the digest",
			FS:       sumsFS("BLAKE2b-256 (hello.txt) = " + helloDigest),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a tagged line with a length out of range",
			FS:       sumsFS("BLAKE2b-1024 (hello.txt) = " + helloDigest),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a tagged line with a length which isn't a multiple of eight",
			FS:       sumsFS("BLAKE2b-257 (hello.txt) = " + hello256),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:     "a tagged line with a suffix which isn't a number",
			FS:       sumsFS("BLAKE2b-xyz (hello.txt) = " + helloDigest),
			Args:     []string{"-c", "sums.txt"},
			WantErr:  "b2sum: sums.txt: no properly formatted checksum lines found\n",
			WantExit: 1,
		},
		{
			Name:    "a reversed line after a standard one is refused",
			FS:      sumsFS(good, helloDigest+" foo.txt"),
			Args:    []string{"-c", "sums.txt"},
			Want:    "hello.txt: OK\n",
			WantErr: "b2sum: WARNING: 1 line is improperly formatted\n",
		},
		{
			Name: "a standard line after a reversed one names the extra blank",
			FS:   sumsFS(helloDigest+" gone.txt", good),
			Args: []string{"-c", "sums.txt"},
			Want: "gone.txt: FAILED open or read\n" +
				" hello.txt: FAILED open or read\n",
			WantErr: "b2sum: gone.txt: file does not exist\n" +
				"b2sum:  hello.txt: file does not exist\n" +
				"b2sum: WARNING: 2 listed files could not be read\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)

	t.Run("an escaped backslash file name", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skipf("not supported on %s", "windows")
		}
		testutil.Once(t, New, testutil.Case{
			FS:   sumsFS(`\` + helloDigest + `  back\\slash.txt`),
			Args: []string{"-c", "sums.txt"},
			Want: `back\slash.txt: OK` + "\n",
		})
	})
}

// TestRunCheckRoundTrip writes checksums with the utility itself and reads
// them back with -c, in the plain and the tagged formats and with a truncated
// digest, ending with a tampered file which must fail the verification.
func TestRunCheckRoundTrip(t *testing.T) {
	gens := []struct {
		name string
		args []string
	}{
		{"plain digests", []string{"hello.txt", "foo.txt"}},
		{"tagged digests", []string{"--tag", "hello.txt", "foo.txt"}},
		{"tagged truncated digests", []string{"--tag", "-l", "256", "hello.txt", "foo.txt"}},
	}

	for _, gen := range gens {
		t.Run(gen.name, func(t *testing.T) {
			stdout := new(bytes.Buffer)
			rt := &coreutils.Runtime{
				Stdout: stdout,
				Stderr: new(bytes.Buffer),
				FS:     testFS(),
			}
			if err := New(rt).Run(t.Context(), gen.args...); err != nil {
				t.Fatalf("Run(%v) error = %v", gen.args, err)
			}

			files := testFS()
			files["sums.txt"] = &fsx.MemoryFile{Data: stdout.Bytes()}
			testutil.Once(t, New, testutil.Case{
				FS:   files,
				Args: []string{"-c", "sums.txt"},
				Want: "hello.txt: OK\nfoo.txt: OK\n",
			})

			files["foo.txt"] = &fsx.MemoryFile{Data: []byte("tampered\n")}
			testutil.Once(t, New, testutil.Case{
				FS:       files,
				Args:     []string{"-c", "sums.txt"},
				Want:     "hello.txt: OK\nfoo.txt: FAILED\n",
				WantErr:  "b2sum: WARNING: 1 computed checksum did NOT match\n",
				WantExit: 1,
			})
		})
	}
}
