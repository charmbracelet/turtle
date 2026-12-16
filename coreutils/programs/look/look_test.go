package look

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

// testFS holds the fixtures used by the tests:
//
//	words.txt:  "apple", "apricot", "banana", "cherry", "date", "zebra"
//	nonl.txt:   "apple\nbanana", without the final newline
//	empty.txt:  ""
//	fold.txt:   "Apple", "banana", "CHERRY", sorted ignoring case
//	utf8.txt:   "apfel", "Äpfel", for the non-ASCII letters
//	accents.txt: "clair", "éclair", "êcole", for a UTF-8 terminator
//	bytes.txt:  "aéclair", "a\xefX", "a\uFFFDb", "a\xffzulu", "clair", "\xffbad"
//	fbytes.txt: "apple", "\xffbad", for the malformed bytes of -d and -f
//	tbytes.txt: "a\xefXb", "aY", sorted in the dictionary order
//	punct.txt:  "a&b", "abc", "x y", sorted in the dictionary order
//	passwd.txt: the daemon, root and rootly passwd lines
//	term.txt:   "id:1", "id:2", "idx:1", "zz:9"
//	dash.txt:   "-alpha", "-x-factor", for a string starting with a dash
//	secret.txt: "hidden", refused by denyFS
//	dict/words: "Apple", "banana", "Cherry", the WORDLIST dictionary
func testFS() fsx.MemoryFS {
	return fsx.MemoryFS{
		"words.txt":   {Data: []byte("apple\napricot\nbanana\ncherry\ndate\nzebra\n")},
		"nonl.txt":    {Data: []byte("apple\nbanana")},
		"empty.txt":   {Data: []byte("")},
		"fold.txt":    {Data: []byte("Apple\nbanana\nCHERRY\n")},
		"utf8.txt":    {Data: []byte("apfel\nÄpfel\n")},
		"accents.txt": {Data: []byte("clair\néclair\nêcole\n")},
		"bytes.txt":   {Data: []byte("aéclair\na\xefX\na\uFFFDb\na\xffzulu\nclair\n\xffbad\n")},
		"fbytes.txt":  {Data: []byte("apple\n\xffbad\n")},
		"tbytes.txt":  {Data: []byte("a\xefXb\naY\n")},
		"punct.txt":   {Data: []byte("a&b\nabc\nx y\n")},
		"passwd.txt":  {Data: []byte("daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin\nroot:x:0:0:root:/root:/bin/bash\nrootly:x:999:999:rootly:/nonexistent:/bin/false\n")},
		"term.txt":    {Data: []byte("id:1\nid:2\nidx:1\nzz:9\n")},
		"dash.txt":    {Data: []byte("-alpha\n-x-factor\n")},
		"secret.txt":  {Data: []byte("hidden\n")},
		"dict/words":  {Data: []byte("Apple\nbanana\nCherry\n")},
	}
}

func TestRunPrefix(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a line beginning with the string is printed",
			FS:   testFS(),
			Args: []string{"apple", "words.txt"},
			Want: "apple\n",
		},
		{
			Name:     "no line matches",
			FS:       testFS(),
			Args:     []string{"az", "words.txt"},
			WantExit: 1,
		},
		{
			Name: "every line of the run is printed",
			FS:   testFS(),
			Args: []string{"a", "words.txt"},
			Want: "apple\napricot\n",
		},
		{
			Name: "the first line is found",
			FS:   testFS(),
			Args: []string{"app", "words.txt"},
			Want: "apple\n",
		},
		{
			Name: "the last line is found",
			FS:   testFS(),
			Args: []string{"zebra", "words.txt"},
			Want: "zebra\n",
		},
		{
			Name: "a line in the middle is found",
			FS:   testFS(),
			Args: []string{"c", "words.txt"},
			Want: "cherry\n",
		},
		{
			// The empty string is the prefix of every line.
			Name: "an empty string prints the whole file",
			FS:   testFS(),
			Args: []string{"", "words.txt"},
			Want: "apple\napricot\nbanana\ncherry\ndate\nzebra\n",
		},
		{
			Name:     "a string longer than its line is not a prefix",
			FS:       testFS(),
			Args:     []string{"apples", "words.txt"},
			WantExit: 1,
		},
		{
			Name:     "an empty file has no lines to print",
			FS:       testFS(),
			Args:     []string{"", "empty.txt"},
			WantExit: 1,
		},
		{
			Name: "a final line without its newline is printed with one",
			FS:   testFS(),
			Args: []string{"ban", "nonl.txt"},
			Want: "banana\n",
		},
		{
			Name:     "the newline is not part of the line",
			FS:       testFS(),
			Args:     []string{"banana\n", "nonl.txt"},
			WantExit: 1,
		},
		{
			Name: "the operands after -- are not options",
			FS:   testFS(),
			Args: []string{"--", "-x", "dash.txt"},
			Want: "-x-factor\n",
		},
		{
			Name: "a string holding a blank is taken whole",
			FS:   testFS(),
			Args: []string{"x y", "punct.txt"},
			Want: "x y\n",
		},
	}
	testutil.Run(t, New, tests)
}

func TestRunDictionaryOrder(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "only blanks and alphanumerics are compared",
			FS:   testFS(),
			Args: []string{"-d", "ab", "punct.txt"},
			Want: "a&b\nabc\n",
		},
		{
			Name: "the long option stands for -d",
			FS:   testFS(),
			Args: []string{"--alphanum", "ab", "punct.txt"},
			Want: "a&b\nabc\n",
		},
		{
			Name: "without -d a punctuation mark must be there",
			FS:   testFS(),
			Args: []string{"ab", "punct.txt"},
			Want: "abc\n",
		},
		{
			Name: "a blank takes part in the comparison",
			FS:   testFS(),
			Args: []string{"-d", "x ", "punct.txt"},
			Want: "x y\n",
		},
		{
			Name:     "a blank makes a difference",
			FS:       testFS(),
			Args:     []string{"-d", "xy", "punct.txt"},
			WantExit: 1,
		},
	}
	testutil.Run(t, New, tests)
}

func TestRunIgnoreCase(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the case of the string is ignored",
			FS:   testFS(),
			Args: []string{"-f", "APPLE", "fold.txt"},
			Want: "Apple\n",
		},
		{
			Name: "the long option stands for -f",
			FS:   testFS(),
			Args: []string{"--ignore-case", "cher", "fold.txt"},
			Want: "CHERRY\n",
		},
		{
			Name: "a prefix in the other case is found",
			FS:   testFS(),
			Args: []string{"-f", "ban", "fold.txt"},
			Want: "banana\n",
		},
		{
			Name:     "without -f the case decides",
			FS:       testFS(),
			Args:     []string{"BAN", "fold.txt"},
			WantExit: 1,
		},
		{
			Name: "both flags apply together",
			FS:   testFS(),
			Args: []string{"-df", "A&B", "punct.txt"},
			Want: "a&b\nabc\n",
		},
	}
	testutil.Run(t, New, tests)
}

func TestRunTerminate(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the string ends at the terminator",
			FS:   testFS(),
			Args: []string{"-t:", "root:foobar", "passwd.txt"},
			Want: "root:x:0:0:root:/root:/bin/bash\n",
		},
		{
			Name: "the long option takes the terminator",
			FS:   testFS(),
			Args: []string{"--terminate=:", "root:", "passwd.txt"},
			Want: "root:x:0:0:root:/root:/bin/bash\n",
		},
		{
			Name:     "without -t the whole string must match",
			FS:       testFS(),
			Args:     []string{"root:foobar", "passwd.txt"},
			WantExit: 1,
		},
		{
			Name: "a terminator missing from the string changes nothing",
			FS:   testFS(),
			Args: []string{"-t:", "rootly", "passwd.txt"},
			Want: "rootly:x:999:999:rootly:/nonexistent:/bin/false\n",
		},
		{
			Name:     "no line begins with the terminated string",
			FS:       testFS(),
			Args:     []string{"-t:", "zzz:", "passwd.txt"},
			WantExit: 1,
		},
		{
			Name: "every line of the terminated run is printed",
			FS:   testFS(),
			Args: []string{"-t", ":", "id:99", "term.txt"},
			Want: "id:1\nid:2\n",
		},
		{
			Name: "the dictionary order also drops the terminator",
			FS:   testFS(),
			Args: []string{"-d", "-t:", "id:99", "term.txt"},
			Want: "id:1\nid:2\nidx:1\n",
		},
		{
			Name:     "an empty terminator truncates nothing",
			FS:       testFS(),
			Args:     []string{"-t", "", "id:99", "term.txt"},
			WantExit: 1,
		},
	}
	testutil.Run(t, New, tests)
}

// A file is searched by its runes, so the non-ASCII letters of the UTF-8
// encoding keep their order, and a byte of a multi-byte sequence alone never
// makes a prefix out of an incomplete rune.
func TestRunUTF8(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "folding reaches the accented letters",
			FS:   testFS(),
			Args: []string{"-f", "ÄPF", "utf8.txt"},
			Want: "Äpfel\n",
		},
		{
			Name: "an accented letter is alphanumeric for -d",
			FS:   testFS(),
			Args: []string{"-d", "Äp", "utf8.txt"},
			Want: "Äpfel\n",
		},
		{
			Name:     "the case of an accented letter matters without -f",
			FS:       testFS(),
			Args:     []string{"äpfel", "utf8.txt"},
			WantExit: 1,
		},
	}
	testutil.Run(t, New, tests)
}

// The binary search finds a run in the middle of a long file, and the linear
// walk from it prints every line of that run.
func TestRunLongFile(t *testing.T) {
	var file, want strings.Builder
	for i := range 1000 {
		fmt.Fprintf(&file, "w%04d\n", i)
	}
	for i := range 100 {
		fmt.Fprintf(&want, "w05%02d\n", i)
	}
	files := fsx.MemoryFS{"many.txt": {Data: []byte(file.String())}}

	testutil.Run(t, New, []testutil.Case{
		{
			Name: "the whole run is printed",
			FS:   files,
			Args: []string{"w05", "many.txt"},
			Want: want.String(),
		},
		{
			Name:     "a run missing in the middle is not found",
			FS:       files,
			Args:     []string{"w10a", "many.txt"},
			WantExit: 1,
		},
	})
}

// The terminator of -t is a character, so a search string is cut after the
// whole encoding of it: a line which only shares the first byte of the
// terminator is not a match.
func TestRunTerminateUTF8(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "the string ends after the whole character",
			FS:   testFS(),
			Args: []string{"-t", "é", "éfoo", "accents.txt"},
			Want: "éclair\n",
		},
		{
			Name: "the other accent is the terminator of its own run",
			FS:   testFS(),
			Args: []string{"-t", "ê", "êcoleX", "accents.txt"},
			Want: "êcole\n",
		},
		{
			Name: "a terminator the string lacks cuts nothing",
			FS:   testFS(),
			Args: []string{"-t", "é", "clair", "accents.txt"},
			Want: "clair\n",
		},
		{
			Name: "a plain terminator still works",
			FS:   testFS(),
			Args: []string{"-t", "c", "clairX", "accents.txt"},
			Want: "clair\n",
		},
		{
			Name:     "no line begins with the cut string",
			FS:       testFS(),
			Args:     []string{"-t", "é", "zz", "accents.txt"},
			WantExit: 1,
		},
		{
			Name:     "more than one character is refused",
			FS:       testFS(),
			Args:     []string{"-t", "clair", "clair", "accents.txt"},
			WantErr:  "look: invalid termination character\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a byte which is no character is refused",
			FS:       testFS(),
			Args:     []string{"-t", "\xff", "clair", "accents.txt"},
			WantErr:  "look: invalid termination character\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
	}
	testutil.Run(t, New, tests)
}

// A string which is no valid UTF-8 is searched for the terminator as it is: a
// byte which starts no encoding stands as the replacement character, and the
// cut ends after the bytes found there, never in the middle of a rune. The
// fixture holds "a\xefX" before "a\uFFFDb": both begin with the first byte of
// the replacement character, so a cut of one byte would print the two lines
// while a cut of the whole encoding prints only the second one.
func TestRunTerminateMalformed(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a stray byte stands for the replacement character",
			FS:   testFS(),
			Args: []string{"-t", "\uFFFD", "\xff", "bytes.txt"},
			Want: "\xffbad\n",
		},
		{
			Name: "the bytes of a real replacement character end the string",
			FS:   testFS(),
			Args: []string{"-t", "\uFFFD", "a\uFFFDz", "bytes.txt"},
			Want: "a\uFFFDb\n",
		},
		{
			Name: "a stray byte ends the string after one byte",
			FS:   testFS(),
			Args: []string{"-t", "\uFFFD", "a\xffq", "bytes.txt"},
			Want: "a\xffzulu\n",
		},
		{
			Name: "an absent replacement character cuts nothing",
			FS:   testFS(),
			Args: []string{"-t", "\uFFFD", "clair", "bytes.txt"},
			Want: "clair\n",
		},
	}
	testutil.Run(t, New, tests)
}

// The bytes of a file or a string which start no valid encoding are kept by the
// plain and -f comparisons and dropped by the -d one, exactly as the invalid
// bytes of a line are, so a malformed run takes part in the search instead of
// breaking it.
func TestRunMalformedBytes(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a stray byte is kept as it is",
			FS:   testFS(),
			Args: []string{"\xffbad", "fbytes.txt"},
			Want: "\xffbad\n",
		},
		{
			Name: "-f keeps a stray byte and folds around it",
			FS:   testFS(),
			Args: []string{"-f", "\xffba", "fbytes.txt"},
			Want: "\xffbad\n",
		},
		{
			Name:     "-f does not drop a stray byte of the line",
			FS:       testFS(),
			Args:     []string{"-f", "bad", "fbytes.txt"},
			WantExit: 1,
		},
		{
			Name: "-d drops a stray byte of the line",
			FS:   testFS(),
			Args: []string{"-d", "bad", "fbytes.txt"},
			Want: "\xffbad\n",
		},
		{
			Name: "-d drops a stray byte of the string as well",
			FS:   testFS(),
			Args: []string{"-d", "\xffbad", "fbytes.txt"},
			Want: "\xffbad\n",
		},
		{
			Name: "both flags drop it and fold what is left",
			FS:   testFS(),
			Args: []string{"-df", "BAD", "fbytes.txt"},
			Want: "\xffbad\n",
		},
		{
			Name: "-d drops a byte cut short by the next one",
			FS:   testFS(),
			Args: []string{"-d", "aX", "tbytes.txt"},
			Want: "a\xefXb\n",
		},
		{
			Name: "-d drops the same short byte from the string",
			FS:   testFS(),
			Args: []string{"-d", "a\xefX", "tbytes.txt"},
			Want: "a\xefXb\n",
		},
	}
	testutil.Run(t, New, tests)
}

// The cases above take each fixture as sorted in the collation they name, which
// is the precondition of the search: this checks they are, so no case finds or
// misses a line by accident.
func TestRunFixturesAreSorted(t *testing.T) {
	tests := []struct {
		file string
		opts options
	}{
		{"words.txt", options{}},
		{"nonl.txt", options{}},
		{"dash.txt", options{}},
		{"term.txt", options{}},
		{"term.txt", options{dictionary: true}},
		{"punct.txt", options{}},
		{"passwd.txt", options{}},
		{"bytes.txt", options{}},
		{"accents.txt", options{}},
		{"fold.txt", options{foldCase: true}},
		{"punct.txt", options{dictionary: true}},
		{"punct.txt", options{dictionary: true, foldCase: true}},
		{"utf8.txt", options{foldCase: true}},
		{"utf8.txt", options{dictionary: true}},
		{"fbytes.txt", options{}},
		{"fbytes.txt", options{foldCase: true}},
		{"fbytes.txt", options{dictionary: true}},
		{"fbytes.txt", options{dictionary: true, foldCase: true}},
		{"tbytes.txt", options{dictionary: true}},
		{"dict/words", options{dictionary: true, foldCase: true}},
	}
	for _, test := range tests {
		name := fmt.Sprintf("%s %d%d", test.file, boolInt(test.opts.dictionary), boolInt(test.opts.foldCase))
		t.Run(name, func(t *testing.T) {
			data, err := fs.ReadFile(testFS(), test.file)
			if err != nil {
				t.Fatalf("ReadFile(%q): %v", test.file, err)
			}
			m := &matcher{dictionary: test.opts.dictionary, foldCase: test.opts.foldCase}
			var lines [][]byte
			for line := range bytes.Lines(data) {
				lines = append(lines, bytes.TrimSuffix(line, []byte{newline}))
			}
			if !slices.IsSortedFunc(lines, func(a, b []byte) int {
				return bytes.Compare(m.form(a), m.form(b))
			}) {
				t.Errorf("%s is not sorted with -d=%v -f=%v", test.file, m.dictionary, m.foldCase)
			}
		})
	}
}

// boolInt returns one for a set flag and zero otherwise, for the sub-test name.
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func TestRunDictionary(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:    "WORDLIST names the dictionary",
			FS:      testFS(),
			Environ: []string{"WORDLIST=dict/words"},
			Args:    []string{"cher"},
			Want:    "Cherry\n",
		},
		{
			Name:    "the case is ignored in the dictionary",
			FS:      testFS(),
			Environ: []string{"WORDLIST=dict/words"},
			Args:    []string{"APPLE"},
			Want:    "Apple\n",
		},
		{
			Name:    "a punctuation mark is ignored in the dictionary",
			FS:      testFS(),
			Environ: []string{"WORDLIST=punct.txt"},
			Args:    []string{"ab"},
			Want:    "a&b\nabc\n",
		},
		{
			Name:     "the dictionary defaults do not reach a file operand",
			FS:       testFS(),
			Environ:  []string{"WORDLIST=dict/words"},
			Args:     []string{"cher", "dict/words"},
			WantExit: 1,
		},
		{
			// A memory file system has no rooted names, so the default
			// dictionary of the runtime is not there to be opened.
			Name:     "the built-in dictionary is read through the runtime",
			FS:       testFS(),
			Args:     []string{"apple"},
			WantErr:  "look: /usr/share/dict/words: invalid argument\n",
			WantExit: 2,
		},
		{
			Name:     "a dictionary which is not there is an error",
			FS:       testFS(),
			Environ:  []string{"WORDLIST=nope.txt"},
			Args:     []string{"apple"},
			WantErr:  "look: nope.txt: file does not exist\n",
			WantExit: 2,
		},
	}
	testutil.Run(t, New, tests)
}

func TestRunFileErrors(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a missing file is an error",
			FS:       testFS(),
			Args:     []string{"apple", "nope.txt"},
			WantErr:  "look: nope.txt: file does not exist\n",
			WantExit: 2,
		},
		{
			Name:     "an unreadable file is an error",
			FS:       denyFS{MemoryFS: testFS(), deny: "secret.txt"},
			Args:     []string{"hidden", "secret.txt"},
			WantErr:  "look: secret.txt: permission denied\n",
			WantExit: 2,
		},
		{
			Name:     "the standard input is not searched",
			FS:       testFS(),
			Stdin:    strings.NewReader("apple\n"),
			Args:     []string{"apple", "-"},
			WantErr:  "look: -: file does not exist\n",
			WantExit: 2,
		},
	}
	testutil.Run(t, New, tests)
}

func TestRunWriteError(t *testing.T) {
	// The run goes to the standard output in one buffered write, so a failing
	// output is asked for every line at once and takes none of them.
	out := &failWriter{}
	stderr := &bytes.Buffer{}
	rt := &coreutils.Runtime{Stdout: out, Stderr: stderr, FS: testFS()}
	err := New(rt).Run(t.Context(), "a", "words.txt")

	var exitErr *coreutils.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 2 {
		t.Errorf("Run() error = %v, want exit status 2", err)
	}
	if got, want := out.attempted.String(), "apple\napricot\n"; got != want {
		t.Errorf("stdout was asked for %q, want %q", got, want)
	}
	if got, want := stderr.String(), "look: write error: boom\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

// failWriter is an output which records what it is asked for and takes nothing,
// as a closed pipe does.
type failWriter struct {
	attempted bytes.Buffer
}

// Write implements io.Writer.
func (w *failWriter) Write(p []byte) (int, error) {
	w.attempted.Write(p)
	return 0, errors.New("boom")
}

func TestRunUsageErrors(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "no operand at all",
			FS:       testFS(),
			Args:     []string{},
			WantErr:  "look: missing operand\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "options without a string",
			FS:       testFS(),
			Args:     []string{"-d", "-f"},
			WantErr:  "look: missing operand\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "an extra operand",
			FS:       testFS(),
			Args:     []string{"apple", "words.txt", "nonl.txt"},
			WantErr:  "look: extra operand 'nonl.txt'\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "an invalid option",
			FS:       testFS(),
			Args:     []string{"-q", "apple", "words.txt"},
			WantErr:  "look: invalid option -- 'q'\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "the alternative dictionary is not taken",
			FS:       testFS(),
			Args:     []string{"-a", "apple", "words.txt"},
			WantErr:  "look: invalid option -- 'a'\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "an unknown long option",
			FS:       testFS(),
			Args:     []string{"--alternative", "apple", "words.txt"},
			WantErr:  "look: unrecognized option '--alternative'\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "-t wants an argument",
			FS:       testFS(),
			Args:     []string{"-t"},
			WantErr:  "look: option requires an argument -- 't'\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "the options come before the operands",
			FS:       testFS(),
			Args:     []string{"apple", "words.txt", "-d"},
			WantErr:  "look: extra operand '-d'\nTry 'look --help' for more information.\n",
			WantExit: 2,
		},
	}
	testutil.Run(t, New, tests)
}

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "look", usage)
}

// TestRunWindows checks a file operand written the Windows way.
func TestRunWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the backslash is a separator only on Windows")
	}
	testutil.Run(t, New, []testutil.Case{
		{
			Name: "backslashes name the file",
			FS:   fsx.MemoryFS{"sub/words.txt": {Data: []byte("apple\n")}},
			Args: []string{"apple", `sub\words.txt`},
			Want: "apple\n",
		},
	})
}

// The reading of the file stops when the context is done, even when it is
// done while the file is being read.
func TestRunCancelled(t *testing.T) {
	t.Run("before reading", func(t *testing.T) {
		testutil.Cancelled(t, New, nil, testFS(), "apple", "words.txt")
	})

	t.Run("while reading", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
		rt := &coreutils.Runtime{
			Stdout: stdout,
			Stderr: stderr,
			FS:     cutFS{MemoryFS: testFS(), path: "words.txt", stop: cancel},
		}
		err := New(rt).Run(ctx, "a", "words.txt")

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want context.Canceled", err)
		}
		if got := stdout.String(); got != "" {
			t.Errorf("stdout = %q, want empty", got)
		}
		if got := stderr.String(); got != "" {
			t.Errorf("stderr = %q, want empty", got)
		}
	})
}

// cutFS is a file system which interrupts the reading of one of its files,
// as a caller losing interest midway does.
type cutFS struct {
	fsx.MemoryFS
	path string
	stop context.CancelFunc
}

// Open implements fs.FS.
func (f cutFS) Open(name string) (fs.File, error) {
	file, err := f.MemoryFS.Open(name)
	if err != nil || name != f.path {
		return file, err
	}
	return &cutFile{File: file, stop: f.stop}, nil
}

// cutFile is a file which asks for the end of the run after its first block.
type cutFile struct {
	fs.File
	stop  context.CancelFunc
	reads int
}

// Read implements io.Reader.
func (f *cutFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	f.reads++
	if f.reads == 1 {
		f.stop()
	}
	return n, err
}

// denyFS is a file system which refuses to open one of its files.
type denyFS struct {
	fsx.MemoryFS
	deny string
}

// Open implements fs.FS.
func (f denyFS) Open(name string) (fs.File, error) {
	if name == f.deny {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrPermission}
	}
	return f.MemoryFS.Open(name)
}

// The binary search gives the lines a linear scan of the file finds, whatever
// the string and wherever it falls among the lines.
func TestRunSearch(t *testing.T) {
	long := strings.Repeat("k", 10000)
	files := map[string]string{
		"empty":    "",
		"one":      "m\n",
		"nonl":     "apple\nbanana\ncherry",
		"blank":    "\n\napple\nbanana\n",
		"same":     "aa\naa\naa\naa\n",
		"crlf":     "apple\r\napricot\r\nbanana\r\n",
		"long":     "a\n" + long + "1\n" + long + "2\nz\n",
		"nonlLong": "a\nb\n" + long,
		"newlines": "\n\n\n",
		"words":    "apple\napricot\nbanana\ncherry\ndate\nzebra\n",
	}
	keys := []string{"", "a", "ap", "apple", "apples", "b", "banana\r", "cherry", "c", "z", "zz", "0", "~", "\r", "aa", "aaa", "m", "mm", long[:5000], long + "1", long + "3", "k"}
	for name, data := range files {
		mfs := fsx.MemoryFS{"f": {Data: []byte(data)}}
		for _, key := range keys {
			for _, opts := range [][]string{nil, {"-d"}, {"-f"}, {"-t", "p"}} {
				args := append(slices.Clone(opts), key, "f")
				got := runLook(t, mfs, args)
				if want := scanLook(t, data, args); got != want {
					t.Errorf("%s %q: got %+v, want %+v", name, args[:len(args)-1], got, want)
				}
			}
		}
	}
}

// Lines longer than the window the file is read through are found whole.
func TestRunSearchLongLines(t *testing.T) {
	huge := strings.Repeat("q", 3*blockSize+5)
	files := map[string]string{
		"huge":     "a\n" + strings.Repeat("k", 10000) + "\n" + huge + "1\n" + huge + "2\nz\n",
		"nonlHuge": "a\nb\n" + huge,
	}
	keys := []string{"", "a", "k", "q", huge, huge + "2", huge + "3", "z"}
	for name, data := range files {
		mfs := fsx.MemoryFS{"f": {Data: []byte(data)}}
		for _, key := range keys {
			for _, opts := range [][]string{nil, {"-f"}} {
				args := append(slices.Clone(opts), key, "f")
				got := runLook(t, mfs, args)
				if want := scanLook(t, data, args); got != want {
					t.Errorf("%s %.10q: got %d bytes, exit %d, want %d bytes, exit %d", name, args[:len(args)-1], len(got.stdout), got.code, len(want.stdout), want.code)
				}
			}
		}
	}
}

// scanLook is look done by a linear scan of the lines of data.
func scanLook(t *testing.T, data string, args []string) lookResult {
	t.Helper()
	opts, operands, err := parseFlags(args)
	if err != nil {
		t.Fatalf("parseFlags(%q) error = %v", args, err)
	}
	m := newMatcher(operands[0], opts)
	var out strings.Builder
	for line := range strings.Lines(data) {
		line = strings.TrimSuffix(line, "\n")
		if m.order([]byte(line)) == 0 {
			out.WriteString(line + "\n")
		}
	}
	if out.Len() == 0 {
		return lookResult{code: 1}
	}
	return lookResult{stdout: out.String()}
}

type lookResult struct {
	stdout, stderr string
	code           int
}

func runLook(t *testing.T, fsys fsx.FS, args []string) lookResult {
	t.Helper()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	err := New(&coreutils.Runtime{Stdout: stdout, Stderr: stderr, FS: fsys}).Run(t.Context(), args...)
	return lookResult{stdout: stdout.String(), stderr: stderr.String(), code: testutil.ExitCode(t, err)}
}

// The search goes through every line of a run across the blocks of the file,
// and stops reading once the context is done.
func TestRunSearchBlocks(t *testing.T) {
	var file, want strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&file, "w%06d\n", i)
		if i >= 10000 && i < 11000 {
			fmt.Fprintf(&want, "w%06d\n", i)
		}
	}
	fsys := fsx.MemoryFS{"f": {Data: []byte(file.String())}}
	testutil.Run(t, New, []testutil.Case{
		{Name: "a run across blocks", FS: fsys, Args: []string{"w010", "f"}, Want: want.String()},
		{Name: "the first line", FS: fsys, Args: []string{"w000000", "f"}, Want: "w000000\n"},
		{Name: "the last line", FS: fsys, Args: []string{"w019999", "f"}, Want: "w019999\n"},
		{Name: "before the first line", FS: fsys, Args: []string{"a", "f"}, WantExit: 1},
		{Name: "after the last line", FS: fsys, Args: []string{"x", "f"}, WantExit: 1},
	})

	t.Run("cancelled", func(t *testing.T) {
		testutil.Cancelled(t, New, nil, fsys, "w0", "f")
	})
}
