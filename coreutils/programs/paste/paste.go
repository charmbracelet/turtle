// Package paste implements the POSIX paste utility.
//
// It merges the corresponding lines of the given files, or all the lines of
// each file with -s, writing one output line per input line group. The
// standard input is used for every "-" operand, read one line at a time,
// circularly.
package paste

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/ctxio"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
)

// Prog is the paste core utility.
type Prog struct {
	*coreutils.Runtime

	stdin *bufio.Reader
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run merges the lines of the given files to the standard output. Without -s,
// when an input file can't be opened no output is written at all.
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "paste", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		stdopts.Errorf(p.Runtime, "paste", "%v", err)
		stdopts.TryHelp(p.Runtime, "paste")
		if errors.Is(err, errTrailingBackslash) {
			return &coreutils.ExitError{Code: 1}
		}
		return &coreutils.ExitError{Code: 2}
	}
	if len(operands) == 0 {
		operands = []string{"-"}
	}

	w := output.Stdout(p.Runtime, "paste")
	if opts.serial {
		err = p.serial(ctx, w, opts, operands)
	} else {
		err = p.parallel(ctx, w, opts, operands)
	}
	return w.Finish(1, err)
}

// parallel merges the corresponding lines of the inputs, one output line per
// group, returning write errors unreported.
func (p *Prog) parallel(ctx context.Context, w *output.Writer, opts options, operands []string) error {
	inputs := make([]*input, 0, len(operands))
	ok := true
	for _, operand := range operands {
		in := p.openInput(ctx, operand)
		if in.err != nil {
			p.openErrorf(in)
			ok = false
		}
		inputs = append(inputs, in)
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	defer func() {
		for _, in := range inputs {
			in.close()
		}
	}()

	term := textutil.Delim(opts.zero)
	var row []byte
	appendRow := func(chunk []byte, _ bool) error {
		row = append(row, chunk...)
		return nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		row = row[:0]
		data := false
		for i, in := range inputs {
			if i > 0 {
				row = append(row, opts.delims[(i-1)%len(opts.delims)]...)
			}
			mark := len(row)
			found, err := in.readLine(term, appendRow)
			switch {
			case err != nil && ctx.Err() != nil:
				return ctx.Err()
			case err != nil:
				row = row[:mark]
				w.Errorf("%s: %v", in.label(), patherr.Unwrap(err))
				ok = false
			case found:
				data = true
			}
		}
		if !data {
			break
		}
		row = append(row, term)
		if _, err := w.Write(row); err != nil {
			return err
		}
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// serial concatenates all the lines of each input into one output line per
// input, in the order the operands are given, returning write errors
// unreported. The lines are streamed, not held in memory.
func (p *Prog) serial(ctx context.Context, w *output.Writer, opts options, operands []string) error {
	ok := true
	var items, delim int
	writeChunk := func(chunk []byte, first bool) error {
		if first && items > 0 {
			if _, err := w.WriteString(opts.delims[delim]); err != nil {
				return err
			}
			delim = (delim + 1) % len(opts.delims)
		}
		if _, err := w.Write(chunk); err != nil {
			return err
		}
		return nil
	}
	for _, operand := range operands {
		if err := ctx.Err(); err != nil {
			return err
		}
		in := p.openInput(ctx, operand)
		if in.err != nil {
			if err := w.Flush(); err != nil {
				return err
			}
			p.openErrorf(in)
			ok = false
			continue
		}
		items, delim = 0, 0
		for {
			found, err := in.readLine(textutil.Delim(opts.zero), writeChunk)
			if err != nil {
				if errors.As(err, new(*output.WriteError)) {
					in.close()
					return err
				}
				if ctx.Err() != nil {
					in.close()
					return ctx.Err()
				}
				w.Errorf("%s: %v", in.label(), patherr.Unwrap(err))
				ok = false
				break
			}
			if !found {
				break
			}
			items++
		}
		in.close()
		if err := w.WriteByte(textutil.Delim(opts.zero)); err != nil {
			return err
		}
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// openInput returns an input reading from the operand: the standard input for
// "-", a file otherwise. The standard input is shared by every "-" operand.
func (p *Prog) openInput(ctx context.Context, operand string) *input {
	if operand == "-" {
		if p.stdin == nil {
			if p.Stdin == nil {
				return &input{operand: operand, err: errors.New("no standard input available")}
			}
			p.stdin = bufio.NewReader(ctxio.NewReader(ctx, p.Stdin))
		}
		return &input{operand: operand, r: p.stdin}
	}
	if operand == "" {
		return &input{operand: operand, err: errors.New("invalid zero-length file name")}
	}
	if p.FS == nil {
		return &input{operand: operand, err: errors.New("no file system available")}
	}
	f, err := p.FS.Open(p.FsName(operand))
	if err != nil {
		return &input{operand: operand, err: err}
	}
	return &input{
		operand: operand,
		r:       bufio.NewReader(ctxio.NewReader(ctx, f)),
		c:       f,
	}
}

// openErrorf reports the error of an input which couldn't be opened.
func (p *Prog) openErrorf(in *input) {
	if in.operand == "" {
		stdopts.Errorf(p.Runtime, "paste", "%v", in.err)
		return
	}
	stdopts.Errorf(p.Runtime, "paste", "%s: %v", in.label(), patherr.Unwrap(in.err))
}

// options holds the parsed command line options.
type options struct {
	serial bool
	zero   bool
	delims []string
}

// term returns the byte which terminates an item, both when reading the
// input and when writing the output.
func (o options) term() byte {
	if o.zero {
		return 0
	}
	return '\n'
}

// longOptions maps the long options of paste to the short ones they stand
// for.
var longOptions = map[string]rune{
	"delimiters":      'd',
	"serial":          's',
	"zero-terminated": 'z',
}

// optSet describes the options of paste.
var optSet = getopt.Set{Valued: "d", Long: longOptions}

// usage describes the options of paste.
const usage = `Usage: paste [OPTION]... [FILE]...
Write lines consisting of the sequentially corresponding lines from
each file, separated by TABs, to standard output.

With no FILE, or when FILE is -, read standard input.

  -d, --delimiters=LIST
         reuse characters from LIST instead of TABs
  -s, --serial
         paste one file at a time instead of in parallel
  -z, --zero-terminated
         line delimiter is NUL, not newline
` + stdopts.Tail

// parseFlags parses the options and operands. Option parsing stops at the
// first operand or at "--".
func parseFlags(args []string) (options, []string, error) {
	opts := options{delims: []string{"\t"}}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'd':
			var err error
			opts.delims, err = parseDelims(value)
			if err != nil {
				return fmt.Errorf("%w: %s", err, quoteDelims(value))
			}
		case 's':
			opts.serial = true
		case 'z':
			opts.zero = true
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	return opts, operands, err
}

// errTrailingBackslash marks a delimiter list which ends with an unescaped
// backslash.
var errTrailingBackslash = errors.New("delimiter list ends with an unescaped backslash")

// parseDelims parses a -d list into the delimiter elements. A backslash
// introduces the escapes "\b", "\f", "\n", "\r", "\t", "\v", "\\" and "\0"
// (the empty string); any other character following a backslash stands for
// itself. A list ending with an unescaped backslash is an error.
func parseDelims(list string) ([]string, error) {
	var delims []string
	for i := 0; i < len(list); i++ {
		if list[i] != '\\' {
			delims = append(delims, list[i:i+1])
			continue
		}
		if i+1 == len(list) {
			return nil, errTrailingBackslash
		}
		i++
		switch list[i] {
		case '0':
			delims = append(delims, "")
		case 'b':
			delims = append(delims, "\b")
		case 'f':
			delims = append(delims, "\f")
		case 'n':
			delims = append(delims, "\n")
		case 'r':
			delims = append(delims, "\r")
		case 't':
			delims = append(delims, "\t")
		case 'v':
			delims = append(delims, "\v")
		case '\\':
			delims = append(delims, "\\")
		default:
			delims = append(delims, list[i:i+1])
		}
	}
	if len(delims) == 0 {
		return []string{""}, nil
	}
	return delims, nil
}

// quoteDelims quotes a delimiter list for a diagnostic, in the C quoting
// style used by GNU paste.
func quoteDelims(list string) string {
	return "'" + strings.ReplaceAll(list, "'", `'\''`) + "'"
}

// input is a line source: an open file or the standard input.
type input struct {
	operand string
	r       *bufio.Reader
	c       io.Closer
	err     error
	eof     bool
}

// label returns the name to use on diagnostic messages.
func (in *input) label() string {
	if in.operand == "-" {
		return "standard input"
	}
	return in.operand
}

// readLine calls fn with the chunks of the next item, without its trailing
// line delimiter, first telling whether a chunk is the first of the item. It
// reports whether there was an item; an exhausted input keeps reporting none.
// The errors of fn are returned as is.
func (in *input) readLine(sep byte, fn func(chunk []byte, first bool) error) (bool, error) {
	if in.eof {
		return false, nil
	}
	for first := true; ; first = false {
		s, err := in.r.ReadSlice(sep)
		switch {
		case err == nil:
			return true, fn(s[:len(s)-1], first)
		case errors.Is(err, bufio.ErrBufferFull):
			if err := fn(s, first); err != nil {
				return true, err
			}
		case errors.Is(err, io.EOF):
			in.eof = true
			if first && len(s) == 0 {
				return false, nil
			}
			return true, fn(s, first)
		default:
			in.eof = true
			return false, err
		}
	}
}

// close closes the input file, if any.
func (in *input) close() {
	if in.c != nil {
		in.c.Close()
	}
}

var _ coreutils.Program = (*Prog)(nil)
