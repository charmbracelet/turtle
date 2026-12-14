// Package look implements the look utility, which displays the lines of a
// sorted file beginning with a given string.
//
// The comparison is byte-wise and follows the same collation as the -d and -f
// options of the sort of this project, so a file sorted by it can be searched
// with a binary search: with -d only the blanks and the alphanumeric
// characters take part in it, and with -f the lower case is folded to upper
// case.
package look

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// The dictionary read when no file operand is given, and the environment
// variable naming another one.
const (
	dictEnv  = "WORDLIST"
	dictPath = "/usr/share/dict/words"
)

// newline terminates the lines of the input and of the output.
const newline = '\n'

// Prog is the look core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run prints the lines of the file which begin with the string operand,
// compared as the options ask for. It ends with status 1 when no line matches
// and with 2 when the operands or the file are wrong.
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "look", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "look", err)
	}
	switch {
	case len(operands) == 0:
		return p.usageError("missing operand")
	case len(operands) > 2:
		return p.usageError("extra operand '%s'", operands[2])
	case len(operands) == 1:
		// Without a file the dictionary is read, and it is ordered in its
		// own way.
		opts.dictionary = true
		opts.foldCase = true
		operands = append(operands, p.dictName())
	}

	lines, err := p.readLines(ctx, operands[1])
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stdopts.Errorf(p.Runtime, "look", "%s: %v", operands[1], patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 2, Err: err}
	}

	m := newMatcher(operands[0], opts)
	i, found := m.search(lines)
	if !found {
		return &coreutils.ExitError{Code: 1}
	}
	if err := p.print(ctx, m, lines, i); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		stdopts.Errorf(p.Runtime, "look", "write error: %v", err)
		return &coreutils.ExitError{Code: 2, Err: err}
	}
	return nil
}

// print writes the matching lines from i on, buffering them so that a long run
// doesn't take one write per line.
func (p *Prog) print(ctx context.Context, m *matcher, lines [][]byte, i int) error {
	w := bufio.NewWriter(p.Stdout)
	if err := m.printFrom(ctx, w, lines, i); err != nil {
		return err
	}
	return w.Flush()
}

// usageError reports a wrong operand list and returns the error to exit with.
func (p *Prog) usageError(format string, args ...any) error {
	stdopts.Errorf(p.Runtime, "look", format, args...)
	stdopts.TryHelp(p.Runtime, "look")
	return &coreutils.ExitError{Code: 2}
}

// dictName returns the dictionary to read, which WORDLIST may point somewhere
// else than the system one.
func (p *Prog) dictName() string {
	if name := p.Getenv(dictEnv); name != "" {
		return name
	}
	return dictPath
}

// readLines returns the lines of a file without their terminators. The whole
// file is read, since the binary search needs every line.
func (p *Prog) readLines(ctx context.Context, name string) ([][]byte, error) {
	rc, err := input.Open(p.Runtime, ctx, input.Input{Name: name})
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, err
	}
	return splitLines(data), nil
}

// splitLines splits the contents of a file into its lines, without their
// terminators. A final newline ends the last line instead of opening an empty
// one.
func splitLines(data []byte) [][]byte {
	if len(data) == 0 {
		return nil
	}
	lines := bytes.Split(data, []byte{newline})
	if data[len(data)-1] == newline {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// matcher compares the lines of a file against a search string.
type matcher struct {
	key        []byte
	dictionary bool
	foldCase   bool
}

// newMatcher returns the matcher of a search string, which ends at the first
// terminator and is reduced to the characters taking part in the comparison.
func newMatcher(str string, opts options) *matcher {
	m := &matcher{dictionary: opts.dictionary, foldCase: opts.foldCase}
	if opts.term != 0 {
		if i := strings.IndexRune(str, opts.term); i >= 0 {
			// The string ends after the bytes the terminator takes in it, so
			// a byte which is no valid encoding counts as one character, and
			// a cut never falls in the middle of a rune.
			_, size := utf8.DecodeRuneInString(str[i:])
			str = str[:i+size]
		}
	}
	m.key = m.form([]byte(str))
	return m
}

// order returns a negative, zero or positive value as the line comes before
// the search string, begins with it, or comes after it.
func (m *matcher) order(line []byte) int {
	form := m.form(line)
	if bytes.HasPrefix(form, m.key) {
		return 0
	}
	return bytes.Compare(form, m.key)
}

// search returns the index of the first line beginning with the search string,
// reporting whether the file has one.
func (m *matcher) search(lines [][]byte) (int, bool) {
	i := sort.Search(len(lines), func(j int) bool { return m.order(lines[j]) >= 0 })
	return i, i < len(lines) && m.order(lines[i]) == 0
}

// printFrom writes the lines from i on which begin with the search string,
// each with its terminator.
func (m *matcher) printFrom(ctx context.Context, out *bufio.Writer, lines [][]byte, i int) error {
	for ; i < len(lines) && m.order(lines[i]) == 0; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := out.Write(lines[i]); err != nil {
			return err
		}
		if err := out.WriteByte(newline); err != nil {
			return err
		}
	}
	return nil
}

// form returns the bytes of s which take part in the comparison, decoded as
// UTF-8: the ones -d keeps, folded as -f asks. Every byte which doesn't start
// a valid encoding is kept as it is, unless -d applies.
func (m *matcher) form(s []byte) []byte {
	if !m.dictionary && !m.foldCase {
		return s
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRune(s[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			if !m.dictionary {
				out = append(out, s[i-1])
			}
			continue
		}
		if m.dictionary && !isWordRune(r) {
			continue
		}
		if m.foldCase {
			r = unicode.ToUpper(r)
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}

// isWordRune reports whether r is a blank or an alphanumeric character, the
// set -d compares.
func isWordRune(r rune) bool {
	return r == ' ' || r == '\t' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// optSet describes the options of look.
var optSet = getopt.Set{
	Valued:  "t",
	InOrder: true,
	Long: map[string]rune{
		"alphanum":    'd',
		"ignore-case": 'f',
		"terminate":   't',
	},
}

// usage describes the options of look.
const usage = `Usage: look [OPTION]... STRING [FILE]
Display the lines of a sorted file which begin with STRING.

The lines of FILE must be sorted with the same -d and -f options given
to look. When FILE is omitted, the dictionary named by the WORDLIST
variable, or /usr/share/dict/words, is read, and -d and -f are the
defaults.

  -d, --alphanum
         compare only blanks and alphanumeric characters
  -f, --ignore-case
         ignore the case of alphabetic characters
  -t, --terminate=CHAR
         compare only the characters up to and including the first CHAR
` + stdopts.Tail

// options holds the parsed command line options. term is the -t terminator,
// zero when there is none.
type options struct {
	dictionary bool
	foldCase   bool
	term       rune
}

// parseFlags parses the command line options. Option parsing stops at the
// first operand or at "--", so a search string may start with a dash.
func parseFlags(args []string) (options, []string, error) {
	var opts options
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'd':
			opts.dictionary = true
		case 'f':
			opts.foldCase = true
		case 't':
			term, err := decodeTerm(value)
			if err != nil {
				return err
			}
			opts.term = term
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return options{}, nil, err
	}
	return opts, operands, nil
}

// decodeTerm returns the single character given to -t. An empty value asks for
// no terminator, and one holding more than a character, or a byte which isn't
// a valid encoding, is refused as the BSD utility refuses it.
func decodeTerm(value string) (rune, error) {
	if value == "" {
		return 0, nil
	}
	r, size := utf8.DecodeRuneInString(value)
	if (r == utf8.RuneError && size <= 1) || size != len(value) {
		return 0, errors.New("invalid termination character")
	}
	return r, nil
}

var _ coreutils.Program = (*Prog)(nil)
