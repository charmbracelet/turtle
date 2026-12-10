package grep

import (
	"bytes"
	"errors"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"unicode"
	"unicode/utf8"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

func TestPrefilterNeedles(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string // the needles, the folded ones prefixed with (?i)
	}{
		{name: "literal", args: []string{"foo"}, want: []string{"foo"}},
		{name: "literals around a gap", args: []string{"foo.*bar"}, want: []string{"foo", "bar"}},
		{name: "interval", args: []string{`a\{2\}b`}, want: []string{"aab"}},
		{name: "optional end", args: []string{"fo*"}, want: []string{"f"}},
		{name: "repetition", args: []string{"-E", "(ab)+c"}, want: []string{"ab", "c"}},
		{name: "group joins", args: []string{"-E", "a(bc)d"}, want: []string{"abcd"}},
		{name: "anchors join", args: []string{"-E", `^a\bb$`}, want: []string{"ab"}},
		{name: "ignored case", args: []string{"-i", "TODO"}, want: []string{"(?i)todo"}},
		{name: "ignored case splits at k and s", args: []string{"-i", "mask"}, want: []string{"(?i)ma"}},
		{name: "ignored case keeps digits", args: []string{"-i", "0x1F"}, want: []string{"(?i)0x1f"}},
		{name: "ignored case of a non-ASCII letter", args: []string{"-i", "é"}},
		{name: "exact non-ASCII letter", args: []string{"é"}, want: []string{"é"}},
		{name: "replacement character", args: []string{"a\ufffdb"}, want: []string{"a", "b"}},
		{name: "partly ignored case", args: []string{"-E", "(?i:ab)cd"}, want: []string{"cd"}},
		{name: "case bracket", args: []string{"[Aa]bc"}, want: []string{"bc"}},
		{name: "only ignored case", args: []string{"-E", "(?i:ab).*(?i:c)"}, want: []string{"(?i)ab", "(?i)c"}},
		{name: "ignored case of caseless runes", args: []string{"-i", "中文"}, want: []string{"中文"}},
		{name: "ignored case of a letter among caseless runes", args: []string{"-i", "a中"}, want: []string{"(?i)a中"}},
		{name: "whole line", args: []string{"-x", "foo"}, want: []string{"foo"}},
		{name: "whole word", args: []string{"-w", "foo"}, want: []string{"foo"}},
		{name: "fixed string", args: []string{"-F", "a.b"}, want: []string{"a.b"}},
		{name: "alternation without a shared needle", args: []string{"-E", "foo|bar"}},
		{name: "alternation with a shared prefix", args: []string{"-E", "foobar|foobaz"}, want: []string{"fooba"}},
		{name: "patterns sharing a needle", args: []string{"-e", "foo", "-e", "xfoo"}, want: []string{"foo"}},
		{name: "empty pattern", args: []string{""}},
		{name: "inverted", args: []string{"-v", "foo"}},
		{name: "newline splits", args: []string{"-E", `a\nb`}, want: []string{"a", "b"}},
		{name: "newline with null data", args: []string{"-z", "-E", `a\nb`}, want: []string{"a\nb"}},
		{name: "needle held by another", args: []string{"foo.*foobar"}, want: []string{"foobar"}},
		{name: "repeated needle", args: []string{"foo.*foo"}, want: []string{"foo"}},
		{name: "longest needles", args: []string{"a.*bb.*ccc.*dddd.*eeeee"}, want: []string{"eeeee", "dddd", "ccc", "bb"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			opts, operands, err := parseFlags(test.args)
			if err != nil {
				t.Fatalf("parseFlags() error = %v", err)
			}
			patterns, _, err := (&Prog{}).collectPatterns(t.Context(), opts, operands)
			if err != nil {
				t.Fatalf("collectPatterns() error = %v", err)
			}
			m, err := newMatcher(patterns, opts)
			if err != nil {
				t.Fatalf("newMatcher() error = %v", err)
			}
			var got []string
			if m.pre != nil {
				for _, n := range m.pre.needles {
					prefix := ""
					if n.fold {
						prefix = "(?i)"
					}
					got = append(got, prefix+string(n.text))
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("needles = %q, want %q", got, test.want)
			}
		})
	}
}

// TestSearchableFold checks that every rune a folded needle may hold
// stands for one string once lowered: all the runes it folds to encode the
// same way, with their ASCII letters lowered. Among the ASCII letters, only
// k and s fold to other runes, the Kelvin sign and the long s.
func TestSearchableFold(t *testing.T) {
	var unsearchable []rune
	for r := range rune(unicode.MaxRune + 1) {
		if r == '\n' || !searchable(r, true, '\n') {
			if r < utf8.RuneSelf && r != '\n' {
				unsearchable = append(unsearchable, r)
			}
			continue
		}
		want := bytes.ToLower(utf8.AppendRune(nil, r))
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			got := utf8.AppendRune(nil, f)
			lower(got, got)
			if !bytes.Equal(got, want) {
				t.Fatalf("rune %U folds to %U, lowered %q, want %q", r, f, got, want)
			}
		}
	}
	if want := []rune("KSks"); !slices.Equal(unsearchable, want) {
		t.Errorf("unsearchable folded ASCII = %q, want %q", unsearchable, want)
	}
}

// TestLower checks the lowering eight bytes at a time against the one of
// each byte, with every byte value in every place of a word.
func TestLower(t *testing.T) {
	src := make([]byte, 256*8+7)
	for i := range src {
		src[i] = byte(i * 9 / 8)
	}
	got := make([]byte, len(src))
	lower(got, src)
	for i, c := range src {
		want := c
		if 'A' <= c && c <= 'Z' {
			want += 'a' - 'A'
		}
		if got[i] != want {
			t.Fatalf("lower() byte %d = %#x, want %#x for %#x", i, got[i], want, c)
		}
	}
}

func TestPrefilterFind(t *testing.T) {
	tests := []struct {
		name    string
		needles []string
		input   string
		want    []int // the starts of the lines found
	}{
		{name: "one needle", needles: []string{"b"}, input: "a\nb\nab\n", want: []int{2, 4}},
		{name: "none found", needles: []string{"c"}, input: "a\nb\n"},
		{name: "needles on different lines", needles: []string{"a", "b"}, input: "a\nb\na\n"},
		{name: "needles on one line", needles: []string{"a", "b"}, input: "a\nb\nba\nab\n", want: []int{4, 7}},
		{name: "furthest needle first", needles: []string{"a", "b"}, input: "b\nb\nab\n", want: []int{4}},
		{name: "last line without terminator", needles: []string{"a"}, input: "b\na", want: []int{2}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pre := &prefilter{}
			for _, text := range test.needles {
				pre.needles = append(pre.needles, needle{text: []byte(text)})
			}
			buf := []byte(test.input)
			next := slices.Repeat([]int{-1}, len(test.needles))
			var got []int
			for from := 0; from < len(buf); {
				start, found := pre.find(buf, nil, from, len(buf), '\n', next)
				if !found {
					break
				}
				got = append(got, start)
				from = len(buf)
				if i := bytes.IndexByte(buf[start:], '\n'); i >= 0 {
					from = start + i + 1
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("found lines at %v, want %v", got, test.want)
			}
		})
	}
}

// TestRunLongLines checks a line longer than the input buffer, which grows
// for it, and the next input, which starts on a buffer of the usual size.
func TestRunLongLines(t *testing.T) {
	long := strings.Repeat("x", chunkSize) + "foo"
	runTest(t, runTestArgs{
		args:  []string{"-n", "foo", "a", "b"},
		files: fsx.MemoryFS{"a": {Data: []byte("foo\n" + long + "\nbar\n")}, "b": {Data: []byte("bar\nfoo\n")}},
		want:  "a:1:foo\na:2:" + long + "\nb:2:foo\n",
	})
}

// TestRunEmptyReads checks that reads returning nothing are retried, up to
// as many in a row as bufio allows.
func TestRunEmptyReads(t *testing.T) {
	tests := []struct {
		name     string
		empty    int
		want     string
		wantErr  string
		wantExit int
	}{
		{name: "retried", empty: 99, want: "foo\n"},
		{name: "too many", empty: 100, wantErr: "grep: (standard input): multiple Read calls return no data or error\n", wantExit: 2},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			for _, search := range searches {
				t.Run(search.name, func(t *testing.T) {
					testutil.Once(t, search.new, testutil.Case{
						Args:     []string{"foo"},
						Stdin:    &emptyReader{empty: test.empty, data: []byte("bar\nfoo\n")},
						Want:     test.want,
						WantErr:  test.wantErr,
						WantExit: test.wantExit,
					})
				})
			}
		})
	}
}

// emptyReader returns nothing on as many reads in a row as empty, before
// each read of the rest of its data.
type emptyReader struct {
	empty, reads int
	data         []byte
}

func (r *emptyReader) Read(p []byte) (int, error) {
	if r.reads < r.empty {
		r.reads++
		return 0, nil
	}
	r.reads = 0
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// FuzzSearches checks that the prefiltered search agrees with the one line
// by line. The inputs are built from tokens which the scan treats
// differently: lines with or without the needles, case variants with the
// Kelvin sign and the long s, null bytes, carriage returns, invalid bytes,
// lines longer than the buffer and a missing last terminator. The options
// are those which change what the scan does or shows. The seed corpus is
// random, from a fixed seed, so a plain test run covers it too.
func FuzzSearches(f *testing.F) {
	rng := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		script := make([]byte, rng.IntN(64))
		for i := range script {
			script[i] = byte(rng.IntN(len(fuzzTokens) + 1))
		}
		f.Add(script, rng.Uint32())
	}
	f.Fuzz(func(t *testing.T, script []byte, choice uint32) {
		c := newFuzzCase(script, choice)
		want := c.run(t, &Prog{lineByLine: true})
		got := c.run(t, &Prog{buf: make([]byte, c.bufSize)})
		if got != want {
			t.Errorf("grep %q on %q\nprefiltered: %+v\nline by line: %+v", c.args, c.input, got, want)
		}
	})
}

// fuzzTokens are the pieces of the fuzzed inputs. The token past the last
// one repeats the one before, so a line outgrows the buffer.
var fuzzTokens = []string{
	"foo", "FOO", "Foo", "bar", "BAR", "baz", "xfoo", "fo", "o", "a.b", "axb",
	"task", "TASK", "ta\u017fk", "tas\u212a", "\ufffd", "\xff", " ", "_",
	"\n", "\n", "\n", "\x00", "\r", "\r\n",
}

// fuzzPatterns are the patterns of the fuzzed searches, each extracting
// its needles differently.
var fuzzPatterns = [16][]string{
	{"foo"},
	{"foo.*bar"},
	{"-w", "foo"},
	{"-x", "foo"},
	{"-F", "a.b"},
	{"-E", "fo+(bar|baz)"},
	{"-E", "foo|bar"},
	{"task"},
	{"-e", "foo", "-e", "xfoo"},
	{"\ufffd"},
	{`o\b`},
	{"^foo"},
	{"bar$"},
	{"-E", "(foo|FOO)x?bar"},
	{`a\.b`},
	{"-E", "fo{2}"},
}

// fuzzCase is one fuzzed search: its arguments, and its input on two files
// or on the standard input.
type fuzzCase struct {
	args    []string
	input   []byte
	source  int // 0 for files, 1 to 5 for the standard input read in pieces
	bufSize int
}

// newFuzzCase decodes a fuzzed search: script picks the tokens of the input
// and choice the options.
func newFuzzCase(script []byte, choice uint32) fuzzCase {
	var c fuzzCase
	var last string
	for _, b := range script {
		i := int(b) % (len(fuzzTokens) + 1)
		if i == len(fuzzTokens) {
			c.input = append(c.input, strings.Repeat(last, 40)...)
			continue
		}
		last = fuzzTokens[i]
		c.input = append(c.input, last...)
	}
	pick := func(n uint32) uint32 {
		v := choice % n
		choice /= n
		return v
	}
	c.args = []string{"-n", "-b"}
	c.args = append(c.args, [][]string{{}, {"-c"}, {"-l"}, {"-L"}, {"-q"}, {"-o"}}[pick(6)]...)
	c.args = append(c.args, [][]string{{}, {"-A1"}, {"-B1"}, {"-C1"}, {"-A2", "-B3"}, {"-C0"}, {"-A0", "-B1"}}[pick(7)]...)
	c.args = append(c.args, [][]string{{}, {"-m0"}, {"-m1"}, {"-m2"}}[pick(4)]...)
	c.args = append(c.args, [][]string{{}, {"-a"}, {"-I"}}[pick(3)]...)
	c.args = append(c.args, [][]string{{}, {"-z"}}[pick(2)]...)
	c.args = append(c.args, [][]string{{}, {"--color=always"}}[pick(2)]...)
	c.args = append(c.args, [][]string{{}, {"-i"}}[pick(2)]...)
	c.args = append(c.args, fuzzPatterns[pick(16)]...)
	c.source = int(pick(6))
	c.bufSize = 1 + int(pick(64))
	if c.source == 0 {
		c.args = append(c.args, "a", "b")
	}
	return c
}

// fuzzResult is what a fuzzed search wrote and returned.
type fuzzResult struct {
	stdout, stderr string
	code           int
}

// errBroken is the error of a standard input which breaks before its end.
var errBroken = errors.New("broken")

// brokenReader returns errBroken along with the last of its data.
type brokenReader struct {
	data []byte
}

func (r *brokenReader) Read(p []byte) (int, error) {
	n := copy(p, r.data)
	r.data = r.data[n:]
	if len(r.data) == 0 {
		return n, errBroken
	}
	return n, nil
}

// stallingReader returns nothing on every other read, and a few bytes on
// the others.
type stallingReader struct {
	data  []byte
	stall bool
}

func (r *stallingReader) Read(p []byte) (int, error) {
	r.stall = !r.stall
	if r.stall {
		return 0, nil
	}
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), 3)], r.data)
	r.data = r.data[n:]
	return n, nil
}

// run runs the search with the program p, which it sets up.
func (c fuzzCase) run(t *testing.T, p *Prog) fuzzResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	p.Runtime = &coreutils.Runtime{Stdout: &stdout, Stderr: &stderr}
	half := len(c.input) / 2
	switch c.source {
	case 0:
		p.FS = fsx.MemoryFS{"a": {Data: c.input[:half]}, "b": {Data: c.input[half:]}}
	case 1:
		p.Stdin = iotest.OneByteReader(bytes.NewReader(c.input))
	case 2:
		p.Stdin = iotest.DataErrReader(iotest.HalfReader(bytes.NewReader(c.input)))
	case 3:
		p.Stdin = io.MultiReader(bytes.NewReader(c.input), iotest.ErrReader(errBroken))
	case 4:
		p.Stdin = &brokenReader{data: c.input}
	case 5:
		p.Stdin = &stallingReader{data: c.input}
	}
	err := p.Run(t.Context(), c.args...)
	code := 0
	if exitErr, ok := errors.AsType[*coreutils.ExitError](err); ok {
		code = exitErr.Code
	} else if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return fuzzResult{stdout: stdout.String(), stderr: stderr.String(), code: code}
}
