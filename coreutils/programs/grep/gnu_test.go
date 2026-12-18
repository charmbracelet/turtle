package grep

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/iotest"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

func TestRunRecursive(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "single directory prefixes the files",
			args:  []string{"-r", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}, "dir/b": {Data: []byte("bar\n")}},
			want:  "dir/a:foo\n",
		},
		{
			name:  "single file operand has no prefix",
			args:  []string{"-r", "foo", "dir/a"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}},
			want:  "foo\n",
		},
		{
			name:  "no operand searches the working directory",
			args:  []string{"-r", "foo"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "sub/b": {Data: []byte("foo\n")}},
			want:  "a:foo\nsub/b:foo\n",
		},
		{
			name:     "no operand with no match",
			args:     []string{"-r", "baz"},
			files:    fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			wantCode: 1,
		},
		{
			name:     "missing starting point",
			args:     []string{"-r", "foo", "missing"},
			files:    fsx.MemoryFS{},
			wantErr:  "grep: missing: file does not exist\n",
			wantCode: 2,
		},
		{
			name:     "missing starting point is suppressed with -s",
			args:     []string{"-r", "-s", "foo", "missing"},
			files:    fsx.MemoryFS{},
			wantCode: 2,
		},
		{
			name:  "more than one starting point",
			args:  []string{"-r", "foo", "d1", "d2"},
			files: fsx.MemoryFS{"d1/a": {Data: []byte("foo\n")}, "d2/b": {Data: []byte("foo\n")}},
			want:  "d1/a:foo\nd2/b:foo\n",
		},
		{
			name:  "count per file",
			args:  []string{"-r", "-c", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\nfoo\n")}, "dir/b": {Data: []byte("bar\n")}},
			want:  "dir/a:2\ndir/b:0\n",
		},
		{
			name:  "file names with -l",
			args:  []string{"-r", "-l", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}, "dir/b": {Data: []byte("bar\n")}},
			want:  "dir/a\n",
		},
		{
			name:  "quiet stops at the first match",
			args:  []string{"-r", "-q", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}, "dir/b": {Data: []byte("foo\n")}},
		},
		{
			name:  "long option",
			args:  []string{"--recursive", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}},
			want:  "dir/a:foo\n",
		},
		{
			name: "-R follows the symbolic links met below",
			args: []string{"-R", "foo", "dir"},
			files: fsx.MemoryFS{
				"dir/a":  {Data: []byte("foo\n")},
				"dir/ln": {Mode: fs.ModeSymlink, Data: []byte("a")},
			},
			want: "dir/a:foo\ndir/ln:foo\n",
		},
		{
			name: "-r skips the symbolic links met below",
			args: []string{"-r", "foo", "dir"},
			files: fsx.MemoryFS{
				"dir/a":  {Data: []byte("foo\n")},
				"dir/ln": {Mode: fs.ModeSymlink, Data: []byte("a")},
			},
			want: "dir/a:foo\n",
		},
		{
			name:  "standard input operand is searched as it is",
			args:  []string{"-r", "foo", "-"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunOptionD(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "recurse",
			args:  []string{"-d", "recurse", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}},
			want:  "dir/a:foo\n",
		},
		{
			name:     "skip",
			args:     []string{"-d", "skip", "foo", "dir"},
			files:    fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}},
			wantCode: 1,
		},
		{
			name:     "read fails on a directory",
			args:     []string{"-d", "read", "foo", "dir"},
			files:    fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}},
			wantErr:  "grep: dir: invalid argument\n",
			wantCode: 2,
		},
		{
			name:     "read is the default",
			args:     []string{"foo", "dir"},
			files:    fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}},
			wantErr:  "grep: dir: invalid argument\n",
			wantCode: 2,
		},
		{
			name:     "invalid action",
			args:     []string{"-d", "frob", "foo"},
			wantErr:  "grep: invalid argument 'frob' for '--directories'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
		{
			name:     "invalid device action",
			args:     []string{"-D", "frob", "foo"},
			wantErr:  "grep: invalid argument 'frob' for '--devices'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunFileSelection(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "include",
			args:  []string{"-r", "--include=*.txt", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}, "dir/b": {Data: []byte("foo\n")}},
			want:  "dir/a.txt:foo\n",
		},
		{
			name:  "exclude",
			args:  []string{"-r", "--exclude=*.txt", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}, "dir/b": {Data: []byte("foo\n")}},
			want:  "dir/b:foo\n",
		},
		{
			name:  "the last matching option wins",
			args:  []string{"-r", "--include=*.txt", "--exclude=a.txt", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}, "dir/b.txt": {Data: []byte("foo\n")}},
			want:  "dir/b.txt:foo\n",
		},
		{
			name:     "no match excludes when the first option includes",
			args:     []string{"-r", "--include=*.log", "foo", "dir"},
			files:    fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}},
			wantCode: 1,
		},
		{
			name:  "no match includes when the first option excludes",
			args:  []string{"-r", "--exclude=*.log", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}},
			want:  "dir/a.txt:foo\n",
		},
		{
			name:  "include matches the command-line name suffixes",
			args:  []string{"-r", "--include=*.txt", "foo", "dir/a.txt", "dir/b"},
			files: fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}, "dir/b": {Data: []byte("foo\n")}},
			want:  "dir/a.txt:foo\n",
		},
		{
			name:     "exclude matches the whole command-line name",
			args:     []string{"-r", "--exclude=dir/a.txt", "foo", "dir/a.txt"},
			files:    fsx.MemoryFS{"dir/a.txt": {Data: []byte("foo\n")}},
			wantCode: 1,
		},
		{
			name:  "exclude-dir",
			args:  []string{"-r", "--exclude-dir=sub", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}, "dir/sub/b": {Data: []byte("foo\n")}},
			want:  "dir/a:foo\n",
		},
		{
			name:     "exclude-dir matches a command-line directory",
			args:     []string{"-r", "--exclude-dir=sub", "foo", "dir/sub"},
			files:    fsx.MemoryFS{"dir/sub/b": {Data: []byte("foo\n")}},
			wantCode: 1,
		},
		{
			name:  "exclude-dir ignores trailing slashes",
			args:  []string{"-r", "--exclude-dir=sub/", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\n")}, "dir/sub/b": {Data: []byte("foo\n")}},
			want:  "dir/a:foo\n",
		},
		{
			name: "exclude-from",
			args: []string{"-r", "--exclude-from=list", "foo", "dir"},
			files: fsx.MemoryFS{
				"dir/a": {Data: []byte("foo\n")},
				"dir/b": {Data: []byte("foo\n")},
				"dir/c": {Data: []byte("foo\n")},
				"list":  {Data: []byte("# comment\n\nb\n")},
			},
			want: "dir/a:foo\ndir/c:foo\n",
		},
		{
			name: "exclude-from hash line is a pattern",
			args: []string{"-r", "--exclude-from=list", "foo", "dir"},
			files: fsx.MemoryFS{
				"dir/#hash": {Data: []byte("foo\n")},
				"dir/a":     {Data: []byte("foo\n")},
				"list":      {Data: []byte("#hash\n")},
			},
			want: "dir/a:foo\n",
		},
		{
			name: "exclude-from before include",
			args: []string{"-r", "--exclude-from=list", "--include=*.txt", "foo", "dir"},
			files: fsx.MemoryFS{
				"dir/a.txt": {Data: []byte("foo\n")},
				"dir/b.log": {Data: []byte("foo\n")},
				"list":      {Data: []byte("*.txt\n")},
			},
			want: "dir/a.txt:foo\ndir/b.log:foo\n",
		},
		{
			name: "include before exclude-from",
			args: []string{"-r", "--include=*.txt", "--exclude-from=list", "foo", "dir"},
			files: fsx.MemoryFS{
				"dir/a.txt": {Data: []byte("foo\n")},
				"dir/b.log": {Data: []byte("foo\n")},
				"list":      {Data: []byte("*.txt\n")},
			},
			wantCode: 1,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunOptionM(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "stops after the count",
			args:  []string{"-m", "1", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo\n"),
			want:  "foo\n",
		},
		{
			name:     "zero stops without reading",
			args:     []string{"-m", "0", "foo"},
			stdin:    bytes.NewBufferString("foo\n"),
			wantCode: 1,
		},
		{
			name:     "zero writes no count",
			args:     []string{"-m", "0", "-c", "foo"},
			stdin:    bytes.NewBufferString("foo\n"),
			wantCode: 1,
		},
		{
			name:     "zero skips missing files",
			args:     []string{"-m", "0", "foo", "missing"},
			wantCode: 1,
		},
		{
			name:     "zero skips missing starting points",
			args:     []string{"-m", "0", "-r", "foo", "missing"},
			wantCode: 1,
		},
		{
			name:  "minus one never stops",
			args:  []string{"-m", "-1", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:  "negative count is unlimited",
			args:  []string{"-m", "-5", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:  "leading space is accepted",
			args:  []string{"-m", " 2", "foo"},
			stdin: bytes.NewBufferString("foo\nfoo\nfoo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:  "overflow clamps to unlimited",
			args:  []string{"-m", "999999999999999999999999", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:  "negative overflow is unlimited",
			args:  []string{"-m", "-999999999999999999999999", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:     "trailing space is refused",
			args:     []string{"-m", "2 ", "foo"},
			wantErr:  "grep: invalid max count '2 '\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
		{
			name:  "count is capped",
			args:  []string{"-m", "1", "-c", "foo"},
			stdin: bytes.NewBufferString("foo\nfoo\nfoo\n"),
			want:  "1\n",
		},
		{
			name:  "trailing context is still written",
			args:  []string{"-m", "1", "-A", "1", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nbaz\n"),
			want:  "foo\nbar\n",
		},
		{
			name:     "invalid count",
			args:     []string{"-m", "x", "foo"},
			wantErr:  "grep: invalid max count 'x'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

// TestRunOptionMLeavesInputUnread checks that -m stops reading once the
// selected lines it asks for and their trailing context are written:
// reading on would meet the error the input breaks with, as a pipe that
// sends the rest later would block.
func TestRunOptionMLeavesInputUnread(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		input string
		want  string
	}{
		{name: "without context", args: []string{"-m1", "foo"}, input: "foo\nbar\nbaz\n", want: "foo\n"},
		{name: "after the trailing context", args: []string{"-m1", "-A1", "foo"}, input: "foo\nbar\n", want: "foo\nbar\n"},
		{name: "after the trailing context with -o", args: []string{"-m1", "-o", "-A1", "foo"}, input: "foo\nbar\n", want: "foo\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, search := range searches {
				t.Run(search.name, func(t *testing.T) {
					stdin := io.MultiReader(strings.NewReader(test.input), iotest.ErrReader(errors.New("read past the input")))
					testutil.Once(t, search.new, testutil.Case{Args: test.args, Stdin: stdin, Want: test.want})
				})
			}
		})
	}
}

func TestRunOptionO(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "each match on its own line",
			args:  []string{"-o", "foo"},
			stdin: bytes.NewBufferString("foo bar foo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:  "byte offset of each match",
			args:  []string{"-o", "-b", "foo"},
			stdin: bytes.NewBufferString("afoo bfoo\n"),
			want:  "1:foo\n6:foo\n",
		},
		{
			name:  "line number of each match",
			args:  []string{"-o", "-n", "foo"},
			stdin: bytes.NewBufferString("bar\nfoo foo\n"),
			want:  "2:foo\n2:foo\n",
		},
		{
			name:  "longest alternative",
			args:  []string{"-o", "-E", "ab|abc"},
			stdin: bytes.NewBufferString("abcd abc\n"),
			want:  "abc\nabc\n",
		},
		{
			name:  "fixed strings",
			args:  []string{"-o", "-F", "a.c"},
			stdin: bytes.NewBufferString("xa.cya.c\n"),
			want:  "a.c\na.c\n",
		},
		{
			name:  "multiple patterns match left to right",
			args:  []string{"-o", "-e", "foo", "-e", "o"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:  "nothing for inverted lines",
			args:  []string{"-o", "-v", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\n"),
		},
		{
			name:  "context lines are left out",
			args:  []string{"-o", "-C", "1", "foo"},
			stdin: bytes.NewBufferString("bar\nfoo\nbaz\n"),
			want:  "foo\n",
		},
		{
			name:  "empty matches are left out",
			args:  []string{"-o", "^$"},
			stdin: bytes.NewBufferString("a\n\nb\n"),
		},
		{
			name:  "empty matches of inverted context are left out",
			args:  []string{"-n", "-o", "-v", "-C", "1", "^$"},
			stdin: bytes.NewBufferString("a\n\nb\n"),
		},
		{
			name:  "lines of empty matches still form groups",
			args:  []string{"-o", "-A", "0", "^$"},
			stdin: bytes.NewBufferString("a\n\nb\n\nc\n"),
			want:  "--\n",
		},
		{
			name:  "groups are still separated",
			args:  []string{"-n", "-o", "-A", "0", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo x foo\n"),
			want:  "1:foo\n--\n3:foo\n3:foo\n",
		},
		{
			name:  "context still merges groups",
			args:  []string{"-o", "-C", "1", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nfoo\n"),
			want:  "foo\nfoo\n",
		},
		{
			name:  "groups past the context are separated",
			args:  []string{"-o", "-A", "1", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\nbaz\nfoo\n"),
			want:  "foo\n--\nfoo\n",
		},
		{
			name:  "groups of different inputs are separated",
			args:  []string{"-o", "-A", "0", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("foo\n")}},
			want:  "a:foo\n--\nb:foo\n",
		},
		{
			name:  "matches of inverted context",
			args:  []string{"-n", "-o", "-v", "-C", "1", "foo"},
			stdin: bytes.NewBufferString("foo x foo\nbar\nfoo\n"),
			want:  "1-foo\n1-foo\n3-foo\n",
		},
		{
			name:  "only separators for inverted lines",
			args:  []string{"-o", "-v", "-A", "0", "foo"},
			stdin: bytes.NewBufferString("bar\nfoo\nbaz\n"),
			want:  "--\n",
		},
		{
			name:  "output lines use the input delimiters with -z",
			args:  []string{"-o", "-z", "foo"},
			stdin: bytes.NewBufferString("foo bfoo"),
			want:  "foo\x00foo\x00",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunPrefixes(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "byte offset of the line",
			args:  []string{"-b", "foo"},
			stdin: bytes.NewBufferString("bar\nfoo\n"),
			want:  "4:foo\n",
		},
		{
			name:  "H forces the name of the standard input",
			args:  []string{"-H", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "(standard input):foo\n",
		},
		{
			name:  "H with more than one file",
			args:  []string{"-H", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("foo\n")}},
			want:  "a:foo\nb:foo\n",
		},
		{
			name:  "h suppresses the name",
			args:  []string{"-h", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("foo\n")}},
			want:  "foo\nfoo\n",
		},
		{
			name:  "label of the standard input",
			args:  []string{"-H", "--label=x.c", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "x.c:foo\n",
		},
		{
			name:  "empty label of the standard input",
			args:  []string{"-H", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  ":foo\n",
		},
		{
			name:  "empty label with file names",
			args:  []string{"-l", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "\n",
		},
		{
			name:  "empty label with counts",
			args:  []string{"-c", "-H", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  ":1\n",
		},
		{
			name:  "empty label with a NUL separator",
			args:  []string{"-H", "-Z", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "\x00foo\n",
		},
		{
			name:  "initial tab",
			args:  []string{"-n", "-T", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:  "1:\tfoo\n",
		},
		{
			name:  "initial tab between the fields",
			args:  []string{"-b", "-n", "-T", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:  "1:0:\tfoo\n",
		},
		{
			// The numbers of an input of unknown size, like the standard
			// input, take GNU grep's 19 digit width.
			name:  "initial tab on the standard input",
			args:  []string{"-n", "-T", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "                  1:\tfoo\n",
		},
		{
			name:  "initial tab byte offset on the standard input",
			args:  []string{"-b", "-T", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "                  0:\tfoo\n",
		},
		{
			name:  "field order whatever the option order",
			args:  []string{"-b", "-n", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:  "1:0:foo\n",
		},
		{
			name:  "null byte after the file name",
			args:  []string{"-Z", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("foo\n")}},
			want:  "a\x00foo\nb\x00foo\n",
		},
		{
			name:  "null byte after the name of a matching file",
			args:  []string{"-l", "-Z", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:  "a\x00",
		},
		{
			name:  "null data lines",
			args:  []string{"-z", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\x00foo"),
			want:  "foo\nbar\x00foo\x00",
		},
		{
			name:  "line numbers count the null data lines",
			args:  []string{"-z", "-n", "foo"},
			stdin: bytes.NewBufferString("bar\x00foo"),
			want:  "2:foo\x00",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunContext(t *testing.T) {
	input := "one\ntwo\nthree\nfour\nfive\n"
	tests := []runTestArgs{
		{
			name:  "after context",
			args:  []string{"-A", "1", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "three\nfour\n",
		},
		{
			name:  "before context",
			args:  []string{"-B", "1", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "two\nthree\n",
		},
		{
			name:  "context",
			args:  []string{"-C", "1", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "two\nthree\nfour\n",
		},
		{
			name:  "old style count",
			args:  []string{"-2", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "one\ntwo\nthree\nfour\nfive\n",
		},
		{
			name:  "adjacent groups merge",
			args:  []string{"-E", "-C", "1", "three|five"},
			stdin: bytes.NewBufferString(input),
			want:  "two\nthree\nfour\nfive\n",
		},
		{
			name:  "separator between groups",
			args:  []string{"-E", "-C", "1", "one|five"},
			stdin: bytes.NewBufferString(input),
			want:  "one\ntwo\n--\nfour\nfive\n",
		},
		{
			name:  "no line is written twice",
			args:  []string{"-E", "-C", "2", "two|three"},
			stdin: bytes.NewBufferString(input),
			want:  "one\ntwo\nthree\nfour\nfive\n",
		},
		{
			name:  "context lines are marked with a dash",
			args:  []string{"-E", "-n", "-C", "1", "one|five"},
			stdin: bytes.NewBufferString(input),
			want:  "1:one\n2-two\n--\n4-four\n5:five\n",
		},
		{
			name:  "group separator",
			args:  []string{"-E", "-C", "1", "--group-separator===", "one|five"},
			stdin: bytes.NewBufferString(input),
			want:  "one\ntwo\n==\nfour\nfive\n",
		},
		{
			name:  "no group separator",
			args:  []string{"-E", "-C", "1", "--no-group-separator", "one|five"},
			stdin: bytes.NewBufferString(input),
			want:  "one\ntwo\nfour\nfive\n",
		},
		{
			name:  "inverted context",
			args:  []string{"-v", "-n", "-C", "1", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "1:one\n2:two\n3-three\n4:four\n5:five\n",
		},
		{
			name:  "context of the last line",
			args:  []string{"-A", "1", "five"},
			stdin: bytes.NewBufferString(input),
			want:  "five\n",
		},
		{
			name:  "zero context separates groups",
			args:  []string{"-E", "-A", "0", "one|three|four"},
			stdin: bytes.NewBufferString(input),
			want:  "one\n--\nthree\nfour\n",
		},
		{
			name:  "old style zero context separates groups",
			args:  []string{"-E", "-0", "one|three"},
			stdin: bytes.NewBufferString(input),
			want:  "one\n--\nthree\n",
		},
		{
			name:  "inverted zero context separates groups",
			args:  []string{"-v", "-E", "-B", "0", "two|three"},
			stdin: bytes.NewBufferString(input),
			want:  "one\n--\nfour\nfive\n",
		},
		{
			name:  "no group separator with zero context",
			args:  []string{"-E", "-A", "0", "--no-group-separator", "one|three"},
			stdin: bytes.NewBufferString(input),
			want:  "one\nthree\n",
		},
		{
			name:  "zero context leaves the count alone",
			args:  []string{"-E", "-c", "-A", "0", "one|three"},
			stdin: bytes.NewBufferString(input),
			want:  "2\n",
		},
		{
			name:  "context with the file name",
			args:  []string{"-C", "1", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("x\nfoo\ny\n")}, "b": {Data: []byte("foo\n")}},
			want:  "a-x\na:foo\na-y\n--\nb:foo\n",
		},
		{
			name:  "separator between inputs whose line numbers follow",
			args:  []string{"-B", "1", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("x\ny\nfoo\n")}},
			want:  "a:foo\n--\nb-y\nb:foo\n",
		},
		{
			name: "no separator for inputs without output",
			args: []string{"-C", "1", "foo", "c", "a", "c", "b"},
			files: fsx.MemoryFS{
				"a": {Data: []byte("x\nfoo\ny\n")},
				"b": {Data: []byte("foo\n")},
				"c": {Data: []byte("bar\n")},
			},
			want: "a-x\na:foo\na-y\n--\nb:foo\n",
		},
		{
			name:  "group separator between inputs",
			args:  []string{"-C", "1", "--group-separator=::", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("x\nfoo\ny\n")}, "b": {Data: []byte("foo\n")}},
			want:  "a-x\na:foo\na-y\n::\nb:foo\n",
		},
		{
			name:  "no group separator between inputs",
			args:  []string{"-C", "1", "--no-group-separator", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("x\nfoo\ny\n")}, "b": {Data: []byte("foo\n")}},
			want:  "a-x\na:foo\na-y\nb:foo\n",
		},
		{
			name:  "separator between recursed files",
			args:  []string{"-r", "-A", "1", "foo", "dir"},
			files: fsx.MemoryFS{"dir/a": {Data: []byte("foo\nz\n")}, "dir/b": {Data: []byte("z\nfoo\n")}},
			want:  "dir/a:foo\ndir/a-z\n--\ndir/b:foo\n",
		},
		{
			name:  "separator between the standard input and a file",
			args:  []string{"-A", "1", "foo", "-", "b"},
			stdin: bytes.NewBufferString("foo\nz\n"),
			files: fsx.MemoryFS{"b": {Data: []byte("foo\n")}},
			want:  "(standard input):foo\n(standard input)-z\n--\nb:foo\n",
		},
		{
			name:  "leading space context",
			args:  []string{"-A", " 1", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "three\nfour\n",
		},
		{
			name:  "overflow context clamps",
			args:  []string{"-A", "999999999999999999999999", "three"},
			stdin: bytes.NewBufferString(input),
			want:  "three\nfour\nfive\n",
		},
		{
			name:     "negative context is refused",
			args:     []string{"-A", "-1", "three"},
			wantErr:  "grep: invalid context length argument '-1'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
		{
			name:     "invalid context",
			args:     []string{"-A", "x", "foo"},
			wantErr:  "grep: invalid context length argument 'x'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunOldStyleContext(t *testing.T) {
	input := "one\ntwo\nthree\nfour\nfive\n"
	files := fsx.MemoryFS{"nums": {Data: []byte(input)}}
	tests := []runTestArgs{
		{name: "digits after an option", args: []string{"-n2", "three"}, stdin: bytes.NewBufferString(input), want: "1-one\n2-two\n3:three\n4-four\n5-five\n"},
		{name: "digits before an option", args: []string{"-2n", "three"}, stdin: bytes.NewBufferString(input), want: "1-one\n2-two\n3:three\n4-four\n5-five\n"},
		{name: "digits before another context option", args: []string{"-n2A1", "three"}, stdin: bytes.NewBufferString(input), want: "1-one\n2-two\n3:three\n4-four\n"},
		{name: "digits after a context option", args: []string{"-2nA1", "three"}, stdin: bytes.NewBufferString(input), want: "1-one\n2-two\n3:three\n4-four\n"},
		{name: "digits after the operands", args: []string{"three", "nums", "-2n"}, files: files, want: "1-one\n2-two\n3:three\n4-four\n5-five\n"},
		{name: "leading zero", args: []string{"-n02", "three"}, stdin: bytes.NewBufferString(input), want: "1-one\n2-two\n3:three\n4-four\n5-five\n"},
		{name: "overflow is refused", args: []string{"-999999999999999999999999", "three"}, wantErr: "grep: invalid context length argument '999999999999999999999999'\nTry 'grep --help' for more information.\n", wantCode: 2},
		{name: "a valued option keeps its digits", args: []string{"-A1n2", "three"}, wantErr: "grep: invalid context length argument '1n2'\nTry 'grep --help' for more information.\n", wantCode: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunBinary(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "default reports a match on the standard output",
			args:  []string{"foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\n")}},
			want:  "Binary file a matches\n",
		},
		{
			name:  "a match separates the groups of the next inputs",
			args:  []string{"-A", "0", "foo", "a", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\n")}, "b": {Data: []byte("foo\n")}},
			want:  "Binary file a matches\nBinary file a matches\n--\nb:foo\n",
		},
		{
			name:  "text reads it as text",
			args:  []string{"-a", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\n")}},
			want:  "foo\x00bar\n",
		},
		{
			name:  "text long option",
			args:  []string{"--binary-files=text", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\n")}},
			want:  "foo\x00bar\n",
		},
		{
			name:     "without match",
			args:     []string{"-I", "foo", "a"},
			files:    fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\n")}},
			wantCode: 1,
		},
		{
			name:     "without match long option",
			args:     []string{"--binary-files=without-match", "foo", "a"},
			files:    fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\n")}},
			wantCode: 1,
		},
		{
			name:  "lines before the null byte are output",
			args:  []string{"foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n\x00bar\n")}},
			want:  "foo\n",
		},
		{
			name:  "count of a binary file keeps counting",
			args:  []string{"-c", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00foo\n")}},
			want:  "1\n",
		},
		{
			name:  "max count stops the count of a binary file",
			args:  []string{"-c", "-m", "1", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00bar\nfoo\nfoo\n")}},
			want:  "1\n",
		},
		{
			name:     "invalid binary type",
			args:     []string{"--binary-files=frob", "foo"},
			wantErr:  "grep: invalid argument 'frob' for '--binary-files'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
		{
			name:  "null data keeps the null bytes ordinary",
			args:  []string{"-z", "foo"},
			stdin: bytes.NewBufferString("foo\x00bar"),
			want:  "foo\x00",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunOptionW(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "word at the edges",
			args:  []string{"-w", "foo"},
			stdin: bytes.NewBufferString("foo bar\n"),
			want:  "foo bar\n",
		},
		{
			name:     "not inside a longer word",
			args:     []string{"-w", "bar"},
			stdin:    bytes.NewBufferString("foobar\n"),
			wantCode: 1,
		},
		{
			name:     "underscore is a word constituent",
			args:     []string{"-w", "a"},
			stdin:    bytes.NewBufferString("a_b\n"),
			wantCode: 1,
		},
		{
			name:  "longest alternative among patterns",
			args:  []string{"-w", "-e", "foo", "-e", "foobar"},
			stdin: bytes.NewBufferString("foobar\n"),
			want:  "foobar\n",
		},
		{
			name:  "digits and case",
			args:  []string{"-w", "-i", "x1"},
			stdin: bytes.NewBufferString("X1 y\n"),
			want:  "X1 y\n",
		},
		{
			name:  "non word patterns can still match",
			args:  []string{"-w", "@"},
			stdin: bytes.NewBufferString("a @ b\n"),
			want:  "a @ b\n",
		},
		{
			name:  "inverted",
			args:  []string{"-w", "-v", "foo"},
			stdin: bytes.NewBufferString("foo bar\nbaz\n"),
			want:  "baz\n",
		},
		{
			name:  "only the word matches are printed",
			args:  []string{"-w", "-o", "foo"},
			stdin: bytes.NewBufferString("foo foobar\n"),
			want:  "foo\n",
		},
		{
			name:  "x wins over w",
			args:  []string{"-x", "-w", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunFilesWithoutMatch(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "files without a match",
			args:  []string{"-L", "foo", "a", "b"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("bar\n")}},
			want:  "b\n",
		},
		{
			name:     "standard input without a match",
			args:     []string{"-L", "baz"},
			stdin:    bytes.NewBufferString("foo\n"),
			want:     "(standard input)\n",
			wantCode: 1,
		},
		{
			name:  "a binary file with a match is not listed",
			args:  []string{"-L", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\x00\n")}},
		},
		{
			name:     "long option",
			args:     []string{"--files-without-match", "baz", "a"},
			files:    fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:     "a\n",
			wantCode: 1,
		},
		{
			name:     "zero max count still lists files",
			args:     []string{"-m", "0", "-L", "foo", "a"},
			files:    fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:     "a\n",
			wantCode: 1,
		},
		{
			name:     "zero max count still reports missing files",
			args:     []string{"-m", "0", "-L", "foo", "a", "missing"},
			files:    fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:     "a\n",
			wantErr:  "grep: missing: file does not exist\n",
			wantCode: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunOutputPrecedence(t *testing.T) {
	files := fsx.MemoryFS{"a": {Data: []byte("foo\n")}, "b": {Data: []byte("bar\n")}}
	tests := []runTestArgs{
		{
			name:  "quiet wins over list",
			args:  []string{"-q", "-l", "foo", "a"},
			files: files,
		},
		{
			name:  "quiet wins over count",
			args:  []string{"-c", "-q", "foo", "a"},
			files: files,
		},
		{
			name:  "list wins over count",
			args:  []string{"-c", "-l", "foo", "a"},
			files: files,
			want:  "a\n",
		},
		{
			name:  "last of l and L wins",
			args:  []string{"-l", "-L", "foo", "a", "b"},
			files: files,
			want:  "b\n",
		},
		{
			name:  "l wins over an earlier L",
			args:  []string{"-L", "-l", "foo", "a", "b"},
			files: files,
			want:  "a\n",
		},
		{
			name:  "L wins over count",
			args:  []string{"-c", "-L", "foo", "a", "b"},
			files: files,
			want:  "b\n",
		},
		{
			name:  "count after L does not override it",
			args:  []string{"-L", "-c", "foo", "a", "b"},
			files: files,
			want:  "b\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

func TestRunColor(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		stdin    io.Reader
		files    fsx.MemoryFS
		environ  []string
		want     string
		wantErr  string
		wantCode int
	}{
		{
			name:  "always colors the match",
			args:  []string{"--color=always", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "\x1b[01;31m\x1b[Kfoo\x1b[m\x1b[K\n",
		},
		{
			name:  "plain color option means auto",
			args:  []string{"--color", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:  "never",
			args:  []string{"--color=never", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:  "auto stays off away from a terminal",
			args:  []string{"--color=auto", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:  "colored prefixes and separators",
			args:  []string{"--color=always", "-nH", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want: "\x1b[35m\x1b[Ka\x1b[m\x1b[K" + "\x1b[36m\x1b[K:\x1b[m\x1b[K" +
				"\x1b[32m\x1b[K1\x1b[m\x1b[K" + "\x1b[36m\x1b[K:\x1b[m\x1b[K" +
				"\x1b[01;31m\x1b[Kfoo\x1b[m\x1b[K" + "\n",
		},
		{
			name:  "empty label keeps its color span",
			args:  []string{"--color=always", "-H", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want: "\x1b[35m\x1b[K\x1b[m\x1b[K" + "\x1b[36m\x1b[K:\x1b[m\x1b[K" +
				"\x1b[01;31m\x1b[Kfoo\x1b[m\x1b[K" + "\n",
		},
		{
			name:  "empty label keeps its color span with file names",
			args:  []string{"--color=always", "-l", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "\x1b[35m\x1b[K\x1b[m\x1b[K\n",
		},
		{
			name:  "empty label keeps its color span with counts",
			args:  []string{"--color=always", "-c", "-H", "--label=", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "\x1b[35m\x1b[K\x1b[m\x1b[K" + "\x1b[36m\x1b[K:\x1b[m\x1b[K1\n",
		},
		{
			name:  "NUL file separator is not colored",
			args:  []string{"--color=always", "-H", "-Z", "foo", "a"},
			files: fsx.MemoryFS{"a": {Data: []byte("foo\n")}},
			want:  "\x1b[35m\x1b[Ka\x1b[m\x1b[K\x00" + "\x1b[01;31m\x1b[Kfoo\x1b[m\x1b[K\n",
		},
		{
			name:  "matches of inverted leading context",
			args:  []string{"--color=always", "-v", "-B", "1", "foo"},
			stdin: bytes.NewBufferString("foo\nbar\n"),
			want:  "\x1b[01;31m\x1b[Kfoo\x1b[m\x1b[K\nbar\n",
		},
		{
			name:  "matches of inverted context after the max count",
			args:  []string{"--color=always", "-v", "-m", "1", "-A", "1", "foo"},
			stdin: bytes.NewBufferString("bar\nfoo\n"),
			want:  "bar\n\x1b[01;31m\x1b[Kfoo\x1b[m\x1b[K\n",
		},
		{
			name:    "matches of inverted context take the context color",
			args:    []string{"--color=always", "-v", "-B", "1", "foo"},
			stdin:   bytes.NewBufferString("foo\nbar\n"),
			environ: []string{"GREP_COLORS=ms=01:mc=04"},
			want:    "\x1b[04m\x1b[Kfoo\x1b[m\x1b[K\nbar\n",
		},
		{
			name:    "only matching parts of inverted context take the context color",
			args:    []string{"--color=always", "-o", "-v", "-C", "1", "foo"},
			stdin:   bytes.NewBufferString("foo\nbar\n"),
			environ: []string{"GREP_COLORS=ms=01:mc=04"},
			want:    "\x1b[04m\x1b[Kfoo\x1b[m\x1b[K\n",
		},
		{
			name:    "grep colors from the environment",
			args:    []string{"--color=always", "foo"},
			stdin:   bytes.NewBufferString("foo\n"),
			environ: []string{"GREP_COLORS=ms=04"},
			want:    "\x1b[04m\x1b[Kfoo\x1b[m\x1b[K\n",
		},
		{
			name:    "ne omits the clearing",
			args:    []string{"--color=always", "foo"},
			stdin:   bytes.NewBufferString("foo\n"),
			environ: []string{"GREP_COLORS=ms=01:ne"},
			want:    "\x1b[01mfoo\x1b[m\n",
		},
		{
			name:    "obsolete grep color variable",
			args:    []string{"--color=always", "foo"},
			stdin:   bytes.NewBufferString("foo\n"),
			environ: []string{"GREP_COLOR=07"},
			want:    "\x1b[07m\x1b[Kfoo\x1b[m\x1b[K\n",
		},
		{
			name:  "only the matched parts are colored",
			args:  []string{"--color=always", "b"},
			stdin: bytes.NewBufferString("abc\n"),
			want:  "a\x1b[01;31m\x1b[Kb\x1b[m\x1b[Kc\n",
		},
		{
			name:     "invalid when",
			args:     []string{"--color=frob", "foo"},
			wantErr:  "grep: invalid argument 'frob' for '--color'\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTestEnv(t, test.args, test.stdin, test.files, test.environ, test.want, test.wantErr, test.wantCode)
		})
	}
}

func TestRunOtherGNUOptions(t *testing.T) {
	tests := []runTestArgs{
		{
			name:  "y ignores case",
			args:  []string{"-y", "FOO"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:     "no ignore case cancels i",
			args:     []string{"-i", "--no-ignore-case", "FOO"},
			stdin:    bytes.NewBufferString("foo\n"),
			wantCode: 1,
		},
		{
			name:  "G selects basic expressions",
			args:  []string{"-G", `\(a\)`},
			stdin: bytes.NewBufferString("a\n"),
			want:  "a\n",
		},
		{
			name:     "F and G conflict",
			args:     []string{"-F", "-G", "foo"},
			wantErr:  "grep: conflicting matchers specified\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
		{
			name:     "G and E conflict",
			args:     []string{"-G", "-E", "foo"},
			wantErr:  "grep: conflicting matchers specified\nTry 'grep --help' for more information.\n",
			wantCode: 2,
		},
		{
			name:  "the same matcher repeated",
			args:  []string{"-E", "-E", "a"},
			stdin: bytes.NewBufferString("a\n"),
			want:  "a\n",
		},
		{
			name:  "line buffered is accepted",
			args:  []string{"--line-buffered", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:  "mmap is accepted",
			args:  []string{"--mmap", "foo"},
			stdin: bytes.NewBufferString("foo\n"),
			want:  "foo\n",
		},
		{
			name:  "-1 next to a valued option is a pattern",
			args:  []string{"-e", "-1"},
			stdin: bytes.NewBufferString("foo -1\n"),
			want:  "foo -1\n",
		},
		{
			name:  "attached context count",
			args:  []string{"-C2", "three"},
			stdin: bytes.NewBufferString("one\ntwo\nthree\nfour\nfive\n"),
			want:  "one\ntwo\nthree\nfour\nfive\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runTest(t, test)
		})
	}
}

// runTestEnv runs grep with an environment and compares its output, its
// standard error and its exit status.
func runTestEnv(t *testing.T, args []string, stdin io.Reader, files fsx.MemoryFS, environ []string, want, wantErr string, wantCode int) {
	t.Helper()
	replay := replayable(t, stdin)
	for _, search := range searches {
		t.Run(search.name, func(t *testing.T) {
			stdout := new(bytes.Buffer)
			stderr := new(bytes.Buffer)
			runtime := &coreutils.Runtime{
				Stdin: replay(), Stdout: stdout, Stderr: stderr,
				FS: files, Environ: func() []string { return environ },
			}
			err := search.new(runtime).Run(t.Context(), args...)
			code := 0
			if exitErr, ok := errors.AsType[*coreutils.ExitError](err); ok {
				code = exitErr.Code
			} else if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if code != wantCode {
				t.Errorf("Run() exit code = %d, want %d", code, wantCode)
			}
			if got := stdout.String(); got != want {
				t.Errorf("Run() stdout = %q, want %q", got, want)
			}
			if got := stderr.String(); got != wantErr {
				t.Errorf("Run() stderr = %q, want %q", got, wantErr)
			}
		})
	}
}
