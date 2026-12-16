// Package uniq implements the POSIX uniq utility.
//
// It compares the adjacent lines of the input, writing one copy of each
// repeated group to the output. The input is the standard input when no
// input operand is given or it's "-"; the output is the standard output when
// no output operand is given or it's "-".
package uniq

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/numparse"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
)

// Prog is the uniq core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run filters the adjacent repeated lines of the input, writing one copy of
// each group to the output, as selected by the options.
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "uniq", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "uniq", err)
	}
	var inName, outName string
	switch len(operands) {
	case 0:
	case 1:
		inName = operands[0]
	case 2:
		inName, outName = operands[0], operands[1]
	default:
		stdopts.Errorf(p.Runtime, "uniq", "extra operand '%s'", operands[2])
		stdopts.TryHelp(p.Runtime, "uniq")
		return &coreutils.ExitError{Code: 2}
	}
	if slices.Contains(operands, "") {
		stdopts.Errorf(p.Runtime, "uniq", "invalid zero-length file name")
		return &coreutils.ExitError{Code: 1}
	}

	in := input.Input{Name: inName, Stdin: inName == "" || inName == "-"}
	r, err := input.Open(p.Runtime, ctx, in)
	if err != nil {
		stdopts.Errorf(p.Runtime, "uniq", "%s: %v", in.Label(), patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1}
	}
	defer r.Close()

	out, err := p.openOutput(ctx, outName)
	if err != nil {
		stdopts.Errorf(p.Runtime, "uniq", "%s: %v", outName, patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1}
	}
	err = p.run(ctx, r, in, out, opts)
	if cerr := out.Close(); err == nil && cerr != nil {
		err = asWriteError(cerr)
	}
	return out.Finish(1, err)
}

// run filters the input to out, reporting its read errors, and returning
// write errors unreported.
func (p *Prog) run(ctx context.Context, r io.Reader, in input.Input, out *output.Writer, opts options) error {
	err := p.uniq(ctx, r, out, opts)
	switch {
	case err == nil, errors.As(err, new(*output.WriteError)):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	}
	out.Errorf("%s: %v", in.Label(), patherr.Unwrap(err))
	return &coreutils.ExitError{Code: 1}
}

// asWriteError makes the error closing the output file a write error, as
// the close of the standard output is for GNU uniq.
func asWriteError(err error) error {
	if errors.As(err, new(*output.WriteError)) {
		return err
	}
	return &output.WriteError{Err: patherr.Unwrap(err)}
}

// uniq copies the groups of adjacent equal items of r to out, as the options
// demand. Items are delimited by the byte the options pick. Only the first
// item of a group is kept, along with the count of items: -D writes the
// others as they come.
func (p *Prog) uniq(ctx context.Context, r io.Reader, out *output.Writer, opts options) error {
	delim := textutil.Delim(opts.zeroTerm)
	term := []byte{delim}
	var (
		// Each hands out a fresh slice per item, so first and prevKey
		// stay valid without copying.
		first   []byte
		prevKey []byte
		count   int
	)
	w := groupWriter{out: out, opts: opts}
	err := textutil.Each(ctx, r, delim, func(rec []byte) error {
		key := opts.key(bytes.TrimSuffix(rec, term))
		if count > 0 && bytes.Equal(prevKey, key) {
			count++
			return w.repeat(first, rec, count)
		}
		if count > 0 {
			if err := w.end(first, count); err != nil {
				return err
			}
		}
		first, prevKey, count = rec, key, 1
		return nil
	})
	if err != nil {
		return err
	}
	if count > 0 {
		return w.end(first, count)
	}
	return nil
}

// groupWriter writes the groups of adjacent equal items to an output, as the
// options demand. It remembers whether a group was already written, to
// separate the ones -D delimits.
type groupWriter struct {
	out   *output.Writer
	opts  options
	wrote bool
	buf   []byte
}

// repeat handles the count-th item of a group, rec, whose first item is
// first. With -D, the group is delimited and written from its second item
// on, as the items arrive.
func (w *groupWriter) repeat(first, rec []byte, count int) error {
	if !w.opts.allRepeated {
		return nil
	}
	if count == 2 {
		if w.opts.delimit == delimitPrepend || w.opts.delimit == delimitSeparate && w.wrote {
			if err := w.out.WriteByte(textutil.Delim(w.opts.zeroTerm)); err != nil {
				return err
			}
		}
		w.wrote = true
		if _, err := w.out.Write(first); err != nil {
			return err
		}
	}
	_, err := w.out.Write(rec)
	return err
}

// end writes a finished group of count equal items, as the options demand.
// The groups -D selects were written already.
func (w *groupWriter) end(first []byte, count int) error {
	if w.opts.allRepeated || w.opts.uniqueOnly && count > 1 || w.opts.repeatedOnly && count == 1 {
		return nil
	}
	if w.opts.count {
		w.buf = fmt.Appendf(w.buf[:0], "%7d ", count)
		if _, err := w.out.Write(w.buf); err != nil {
			return err
		}
	}
	_, err := w.out.Write(first)
	return err
}

// key returns the part of the line which takes part in comparisons: the line
// with the first opts.fields fields and opts.chars characters skipped, cut
// to the first opts.checkChars characters when set, and with the case of its
// ASCII letters folded when -i was given.
func (opts options) key(line []byte) []byte {
	key := textutil.SkipChars(opts.skipFields(line, opts.fields), opts.chars)
	if opts.checkChars >= 0 {
		key = limitChars(key, opts.checkChars)
	}
	if opts.ignoreCase {
		key = textutil.FoldCase(key)
	}
	return key
}

// skipFields returns the line with its first n fields skipped. With
// NUL-terminated items, a newline separates fields as well.
func (opts options) skipFields(line []byte, n int) []byte {
	if !opts.zeroTerm {
		return textutil.SkipFields(line, n)
	}
	blank := func(c byte) bool {
		return textutil.IsBlank(c) || c == '\n'
	}
	for ; n > 0 && len(line) > 0; n-- {
		i := 0
		for i < len(line) && blank(line[i]) {
			i++
		}
		for i < len(line) && !blank(line[i]) {
			i++
		}
		line = line[i:]
	}
	return line
}

// delimiter returns the byte which terminates the items: a newline, or a NUL
// with -z.
func (opts options) delimiter() byte {
	if opts.zeroTerm {
		return 0
	}
	return '\n'
}

// limitChars returns s cut to its first n characters, decoding it as UTF-8.
func limitChars(s []byte, n int) []byte {
	i := 0
	for ; n > 0 && i < len(s); n-- {
		_, size := utf8.DecodeRune(s[i:])
		i += size
	}
	return s[:i]
}

// openOutput returns the buffered output operand, which must be closed. An
// empty name or "-" mean the standard output.
func (p *Prog) openOutput(ctx context.Context, name string) (*output.Writer, error) {
	if name == "" || name == "-" {
		return output.Stdout(p.Runtime, "uniq"), nil
	}
	f, err := output.Create(p.Runtime, ctx, name)
	if err != nil {
		return nil, err
	}
	return output.Open(p.Runtime, "uniq", f), nil
}

// options holds the parsed command line options.
type options struct {
	count        bool
	repeatedOnly bool
	uniqueOnly   bool
	allRepeated  bool
	delimit      delimitMethod
	fields       int
	chars        int
	checkChars   int // -1 when -w wasn't given
	ignoreCase   bool
	zeroTerm     bool
}

// delimitMethod is the way the groups of repeated items are delimited by the
// -D option.
type delimitMethod int

const (
	delimitNone     delimitMethod = iota // no delimiter
	delimitPrepend                       // a delimiter before each group
	delimitSeparate                      // a delimiter between groups
)

// optAllRepeated is the option character the --all-repeated long option maps
// to. It stands for no short option: -D takes its optional argument only
// when the long form carries it attached, as in --all-repeated=separate.
const optAllRepeated = '\x00'

// longOptions maps the long options of uniq to the short ones they stand for.
var longOptions = map[string]rune{
	"count":           'c',
	"repeated":        'd',
	"unique":          'u',
	"skip-fields":     'f',
	"skip-chars":      's',
	"ignore-case":     'i',
	"all-repeated":    optAllRepeated,
	"check-chars":     'w',
	"zero-terminated": 'z',
}

// optSet describes the options of uniq.
var optSet = getopt.Set{
	Valued:   "fsw",
	Optional: string(optAllRepeated),
	Long:     longOptions,
}

// usage describes the options of uniq.
const usage = `Usage: uniq [OPTION]... [INPUT [OUTPUT]]
Filter adjacent matching lines from INPUT (or standard input),
writing to OUTPUT (or standard output).

With no options, matching lines are merged to the first occurrence.

  -c, --count
         prefix lines by the number of occurrences
  -d, --repeated
         only print duplicate lines, one for each group
  -D, --all-repeated[=METHOD]
         print all duplicate lines, delimiting the groups with METHOD: none
         (default), prepend or separate
  -f, --skip-fields=N
         avoid comparing the first N fields
  -i, --ignore-case
         ignore differences in case when comparing
  -s, --skip-chars=N
         avoid comparing the first N characters
  -u, --unique
         only print unique lines
  -w, --check-chars=N
         compare no more than N characters in lines
  -z, --zero-terminated
         line delimiter is NUL, not newline
` + stdopts.Tail

// parseFlags parses the command line options. Option parsing stops at the
// first operand or at "--".
func parseFlags(args []string) (options, []string, error) {
	opts := options{checkChars: -1}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'c':
			opts.count = true
		case 'd':
			opts.repeatedOnly = true
		case 'u':
			opts.uniqueOnly = true
		case 'D':
			opts.allRepeated = true
			opts.delimit = delimitNone
		case optAllRepeated:
			method, err := parseDelimit(value)
			if err != nil {
				return err
			}
			opts.allRepeated = true
			opts.delimit = method
		case 'i':
			opts.ignoreCase = true
		case 'z':
			opts.zeroTerm = true
		case 'f':
			n, err := parseSkip(value, "fields")
			if err != nil {
				return err
			}
			opts.fields = n
		case 's':
			n, err := parseSkip(value, "characters")
			if err != nil {
				return err
			}
			opts.chars = n
		case 'w':
			n, err := parseSkip(value, "characters to compare")
			if err != nil {
				return err
			}
			opts.checkChars = n
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return options{}, nil, err
	}
	switch {
	case opts.repeatedOnly && opts.uniqueOnly:
		return options{}, nil, errors.New("printing only duplicated and unique lines is not supported")
	case opts.allRepeated && opts.uniqueOnly:
		return options{}, nil, errors.New("printing all duplicated and unique lines is not supported")
	case opts.count && opts.allRepeated:
		return options{}, nil, errors.New("printing all duplicated lines and repeat counts is meaningless")
	}
	return opts, operands, nil
}

// parseDelimit parses the delimit method of the --all-repeated option, where
// an empty value means none.
func parseDelimit(s string) (delimitMethod, error) {
	switch s {
	case "", "none":
		return delimitNone, nil
	case "prepend":
		return delimitPrepend, nil
	case "separate":
		return delimitSeparate, nil
	}
	return delimitNone, fmt.Errorf("invalid argument '%s' for '--all-repeated'", s)
}

// parseSkip parses a non-negative decimal count of fields or characters to
// skip.
func parseSkip(s string, what string) (int, error) {
	if !numparse.AllDigits(s) {
		return 0, fmt.Errorf("invalid number of %s: '%s'", what, s)
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid number of %s: '%s'", what, s)
	}
	return n, nil
}

var _ coreutils.Program = (*Prog)(nil)
