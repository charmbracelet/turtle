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
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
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

	m := newMatcher(operands[0], opts)
	w := output.Stdout(p.Runtime, "look")
	found, err := p.look(ctx, w, m, operands[1])
	switch {
	case err == nil:
		if !found {
			err = &coreutils.ExitError{Code: 1}
		}
	case ctx.Err() != nil:
		err = ctx.Err()
	case !errors.As(err, new(*output.WriteError)):
		w.Errorf("%s: %v", operands[1], patherr.Unwrap(err))
		err = &coreutils.ExitError{Code: 2, Err: err}
	}
	return w.Finish(2, err)
}

// look prints the lines of the file which begin with the search string to w,
// reporting whether there is one. A regular file is searched in place;
// anything else is read whole first.
func (p *Prog) look(ctx context.Context, w *output.Writer, m *matcher, name string) (bool, error) {
	rc, err := input.Open(p.Runtime, ctx, input.Input{Name: name})
	if err != nil {
		return false, err
	}
	defer rc.Close()

	if f, size, ok := input.Regular(rc); ok {
		if ra, ok := f.(io.ReaderAt); ok {
			return lookAt(ctx, w, m, ra, size)
		}
	}
	data, err := io.ReadAll(rc)
	if err != nil {
		return false, err
	}
	return lookAt(ctx, w, m, bytes.NewReader(data), int64(len(data)))
}

// lookAt is look on a file read at offsets: a binary search finds the first
// line which doesn't come before the search string, and the run of matching
// lines is printed from there.
func lookAt(ctx context.Context, w *output.Writer, m *matcher, f io.ReaderAt, size int64) (bool, error) {
	lf := &lineFile{f: f, size: size}
	// Find the lowest offset whose next line doesn't come before the string.
	lo, hi := int64(0), size
	for lo < hi {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		mid := lo + (hi-lo)/2
		start, err := lf.next(mid)
		if err != nil {
			return false, err
		}
		before := false
		if start < size {
			line, err := lf.line(start)
			if err != nil {
				return false, err
			}
			before = m.order(line) < 0
		}
		if before {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	off, err := lf.next(lo)
	if err != nil {
		return false, err
	}
	found := false
	for n := 0; off < size; n++ {
		if n%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return found, err
			}
		}
		line, err := lf.line(off)
		if err != nil {
			return found, err
		}
		if m.order(line) != 0 {
			break
		}
		found = true
		if _, err := w.Write(line); err != nil {
			return found, err
		}
		if err := w.WriteByte(newline); err != nil {
			return found, err
		}
		off += int64(len(line)) + 1
	}
	return found, nil
}

// lineFile reads the lines of a file at offsets, through a window of the file
// read in blocks.
type lineFile struct {
	f    io.ReaderAt
	size int64
	buf  []byte
	win  []byte // the bytes of the file cached from off
	off  int64
	long []byte // a line longer than the window
}

const blockSize = 32 * 1024

// next returns the offset of the first line starting at off or after it, or
// the size of the file when there is none.
func (lf *lineFile) next(off int64) (int64, error) {
	if off == 0 {
		return 0, nil
	}
	// A line starts at off when the byte before it ends the previous one.
	for pos := off - 1; pos < lf.size; {
		chunk, err := lf.at(pos)
		if err != nil {
			return 0, err
		}
		if i := bytes.IndexByte(chunk, newline); i >= 0 {
			return pos + int64(i) + 1, nil
		}
		pos += int64(len(chunk))
	}
	return lf.size, nil
}

// line returns the line starting at off, before the end of the file, without
// its terminator. It's valid until the next call.
func (lf *lineFile) line(off int64) ([]byte, error) {
	chunk, err := lf.at(off)
	if err != nil {
		return nil, err
	}
	before, _, found := bytes.Cut(chunk, []byte{newline})
	if !found && off != lf.off && off+int64(len(chunk)) < lf.size {
		// The line goes past the window: move the window to its start.
		lf.win = nil
		if chunk, err = lf.at(off); err != nil {
			return nil, err
		}
		before, _, found = bytes.Cut(chunk, []byte{newline})
	}
	if found {
		return before, nil
	}
	pos := off + int64(len(chunk))
	if pos == lf.size {
		return chunk, nil
	}
	line := append(lf.long[:0], chunk...)
	for pos < lf.size {
		chunk, err := lf.at(pos)
		if err != nil {
			return nil, err
		}
		before, _, found := bytes.Cut(chunk, []byte{newline})
		line = append(line, before...)
		if found {
			break
		}
		pos += int64(len(chunk))
	}
	lf.long = line
	return line, nil
}

// at returns the bytes of the window from off, which is before the end of the
// file, reading the block at off when the window doesn't hold it.
func (lf *lineFile) at(off int64) ([]byte, error) {
	if off >= lf.off && off < lf.off+int64(len(lf.win)) {
		return lf.win[off-lf.off:], nil
	}
	if lf.buf == nil {
		lf.buf = make([]byte, blockSize)
	}
	n := int(min(int64(len(lf.buf)), lf.size-off))
	n, err := lf.f.ReadAt(lf.buf[:n], off)
	if n == 0 {
		if err == nil || err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		lf.win = nil
		return nil, err
	}
	lf.win, lf.off = lf.buf[:n], off
	return lf.win, nil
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
