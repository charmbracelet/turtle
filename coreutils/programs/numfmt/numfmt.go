// Package numfmt implements the GNU numfmt utility.
//
// It reformats the numbers given as operands, or read from the standard input
// when there's none, scaling them to and from the SI and the IEC units.
package numfmt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"math/big"
	"strings"
	"unicode/utf8"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
)

// Prog is the numfmt core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run reformats every operand, or the numbers read from the standard input
// when there's none, and writes one line per line of input.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "numfmt", usage, optSet, args); done {
		return err
	}
	opts, err := parseFlags(args)
	if err != nil {
		if _, ok := errors.AsType[*valueError](err); ok {
			stdopts.Errorf(p.Runtime, "numfmt", "%v", err)
			return &coreutils.ExitError{Code: 1}
		}
		return p.usageErrorf("%v", err)
	}
	pr, err := newPrinter(p.Runtime, opts)
	if err != nil {
		stdopts.Errorf(p.Runtime, "numfmt", "%v", err)
		return &coreutils.ExitError{Code: 1}
	}

	err = pr.process(ctx)
	if errors.Is(err, errAbort) {
		// The abort mode stops at the first bad input, keeping whatever the
		// run had written before it.
		if ferr := pr.flush(); ferr != nil {
			return ferr
		}
		return &coreutils.ExitError{Code: 2}
	}
	if err != nil {
		return err
	}
	if err := pr.flush(); err != nil {
		return err
	}
	if !pr.valid {
		if opts.debug {
			pr.warnf("failed to convert some of the input numbers")
		}
		if opts.invalid == invalidFail {
			return &coreutils.ExitError{Code: 2}
		}
	}
	return nil
}

// usageErrorf writes a diagnostic with the hint to the help, as the option
// errors of GNU do, and returns the status they exit with.
func (p *Prog) usageErrorf(format string, args ...any) error {
	stdopts.Errorf(p.Runtime, "numfmt", format, args...)
	stdopts.TryHelp(p.Runtime, "numfmt")
	return &coreutils.ExitError{Code: 1}
}

// printer holds what the options of a run resolved to, along with its output.
type printer struct {
	runtime   *coreutils.Runtime
	out       *bufio.Writer
	opts      options
	autoPad   bool
	padding   int64
	zeroPad   int64
	precision int
	prefix    string
	postfix   string
	grouping  bool
	valid     bool
}

// newPrinter checks the options against each other and reads the format
// string, the way GNU does before taking any number.
func newPrinter(rt *coreutils.Runtime, opts options) (*printer, error) {
	if opts.formatSet && opts.grouping {
		return nil, &valueError{"--grouping cannot be combined with --format"}
	}
	pr := &printer{
		runtime:   rt,
		out:       bufio.NewWriter(rt.Stdout),
		opts:      opts,
		padding:   opts.padding,
		precision: -1,
		grouping:  opts.grouping,
		valid:     true,
	}
	if opts.debug && !opts.grouping && !opts.formatSet &&
		opts.from == scaleNone && opts.to == scaleNone && opts.padding == 0 {
		pr.warnf("no conversion option specified")
	}
	if opts.debug && opts.unitSepSet && !opts.delimiterSet {
		pr.warnf("field delimiters have higher precedence than unit separators")
	}
	if opts.formatSet {
		if err := pr.parseFormat(opts.format); err != nil {
			return nil, err
		}
	}
	if pr.grouping {
		if opts.to != scaleNone {
			return nil, &valueError{"grouping cannot be combined with --to"}
		}
		if opts.debug {
			pr.warnf("grouping has no effect in this locale")
		}
	}
	// A delimiter of their own turns the automatic padding off: the fields of a
	// line no longer stand behind the blanks which lead them.
	pr.autoPad = pr.padding == 0 && !opts.delimiterSet
	return pr, nil
}

// warnf writes one of the messages which never stop the run.
func (pr *printer) warnf(format string, args ...any) {
	stdopts.Errorf(pr.runtime, "numfmt", format, args...)
}

// badInput diagnoses an input numfmt couldn't convert and returns the error
// which tells the caller what to do about it.
func (pr *printer) badInput(format string, args ...any) error {
	if pr.opts.invalid != invalidIgnore {
		pr.warnf(format, args...)
	}
	pr.valid = false
	if pr.opts.invalid == invalidAbort {
		return errAbort
	}
	return errEcho
}

// process converts the operands, or the standard input when there's none.
func (pr *printer) process(ctx context.Context) error {
	if len(pr.opts.operands) > 0 {
		return pr.operands(ctx)
	}
	return pr.stdin(ctx)
}

// operands converts every operand, each one standing for a whole line. The
// header lines count for the standard input alone.
func (pr *printer) operands(ctx context.Context) error {
	if pr.opts.debug && pr.opts.header > 0 {
		pr.warnf("--header ignored with command-line input")
	}
	for _, op := range pr.opts.operands {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := pr.line(op, true); err != nil {
			return err
		}
	}
	return nil
}

// stdin converts the items read from the standard input, after writing the
// first ones as they came for --header. Both the item separator of
// --zero-terminated and the NUL byte which ends a C string of GNU cut an item
// short, so what follows one is left out of the line.
func (pr *printer) stdin(ctx context.Context) error {
	left, delim := pr.opts.header, textutil.Delim(pr.opts.zeroTerminated)
	return textutil.Each(ctx, pr.runtime.Stdin, delim, func(rec []byte) error {
		terminated := len(rec) > 0 && rec[len(rec)-1] == delim
		body := cstring(rec)
		if left > 0 {
			left--
			return pr.write([]byte(body))
		}
		if terminated {
			body = strings.TrimSuffix(body, string(delim))
		}
		return pr.line(body, terminated)
	})
}

// cstring ends a record at the first NUL byte, as the C string GNU copies into
// its output does.
func cstring(rec []byte) string {
	if before, _, ok := bytes.Cut(rec, []byte{0}); ok {
		return string(before)
	}
	return string(rec)
}

// line converts a line and writes it, with its field separator between the
// fields and the item delimiter at the end when the input had one. Only the
// fields --field selects are converted; the others go out as they came, with
// the blanks which lead them.
func (pr *printer) line(line string, terminated bool) error {
	for i, field := 0, uint64(1); ; field++ {
		end := pr.fieldEnd(line, i)
		text := line[i:end]
		out := text
		if pr.opts.includes(field) {
			converted, err := pr.convert(text, field)
			if errors.Is(err, errAbort) {
				return err
			}
			if err == nil {
				out = converted
			}
		}
		if err := pr.write([]byte(out)); err != nil {
			return err
		}
		if end == len(line) {
			break
		}
		if err := pr.write([]byte(pr.separator())); err != nil {
			return err
		}
		i = pr.fieldStep(line, end)
	}
	if !terminated {
		return nil
	}
	return pr.write([]byte{textutil.Delim(pr.opts.zeroTerminated)})
}

// fieldEnd returns where the field of a line which starts at i ends: at the
// delimiter which follows it or, with the blanks of the C locale as
// separators, past the blanks which lead the field and the run of non-blanks
// which follows them.
func (pr *printer) fieldEnd(line string, i int) int {
	if pr.opts.delimiterSet {
		// The empty delimiter is the NUL byte, which no field of a line holds.
		if pr.opts.delimiter == "" {
			return len(line)
		}
		if j := strings.Index(line[i:], pr.opts.delimiter); j >= 0 {
			return i + j
		}
		return len(line)
	}
	for i < len(line) && isBlank(line[i]) {
		i++
	}
	for i < len(line) && !isBlank(line[i]) {
		i++
	}
	return i
}

// separator returns what line writes between two of its fields: the delimiter
// of the run, or the single blank a run without one collapses a blank run to.
func (pr *printer) separator() string {
	if pr.opts.delimiterSet {
		return pr.opts.delimiter
	}
	return " "
}

// fieldStep returns where the field which follows the one ending at end
// starts, past one character of the separator between them.
func (pr *printer) fieldStep(line string, end int) int {
	if pr.opts.delimiterSet {
		if pr.opts.delimiter == "" {
			return end + 1
		}
		return end + len(pr.opts.delimiter)
	}
	_, size := utf8.DecodeRuneInString(line[end:])
	return end + size
}

// convert reads the number a field holds and returns the text to write for it.
func (pr *printer) convert(text string, field uint64) (string, error) {
	body := strings.TrimSuffix(text, pr.opts.suffix)
	blanks := skipBlanks(body, 0)
	if pr.autoPad {
		pr.padding = 0
		// A field which doesn't start the line, or which the blanks lead, is
		// padded to the width it came with.
		if blanks > 0 || field > 1 {
			pr.padding = int64(utf8.RuneCountInString(text))
		}
	}
	v, prec, err := pr.scan(body[blanks:])
	if err != nil {
		return "", err
	}
	return pr.render(pr.scaleUnits(v), prec)
}

// scaleUnits turns a value into the one the unit sizes of the run stand for.
func (pr *printer) scaleUnits(v *big.Rat) *big.Rat {
	if isOne(pr.opts.fromUnit) && isOne(pr.opts.toUnit) {
		return v
	}
	v.Mul(v, new(big.Rat).SetInt(pr.opts.fromUnit))
	return v.Quo(v, new(big.Rat).SetInt(pr.opts.toUnit))
}

func isOne(n *big.Int) bool {
	return n.Cmp(big.NewInt(1)) == 0
}

// isBlank reports whether b separates the fields of a line, as the blanks of
// the C locale do.
func isBlank(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

// write buffers the bytes of an output line.
func (pr *printer) write(b []byte) error {
	if _, err := pr.out.Write(b); err != nil {
		return pr.writeError(err)
	}
	return nil
}

// flush writes what the run has buffered so far.
func (pr *printer) flush() error {
	if err := pr.out.Flush(); err != nil {
		return pr.writeError(err)
	}
	return nil
}

// writeError reports a failure to write the standard output.
func (pr *printer) writeError(err error) error {
	stdopts.Errorf(pr.runtime, "numfmt", "write error: %v", err)
	return &coreutils.ExitError{Code: 1, Err: err}
}
