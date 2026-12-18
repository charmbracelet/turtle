// Package bc implements the POSIX bc arbitrary-precision calculator language.
//
// The program reads statements from the given files and then from the
// standard input, and runs them as they are read. Arithmetic is exact and
// unlimited in precision, and follows the truncation rules the specification
// gives to the scale, ibase and obase registers.
package bc

import (
	"context"
	"errors"
	"io"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Prog is the bc core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// optSet holds the single option of the utility.
var optSet = getopt.Set{Long: map[string]rune{"mathlib": 'l'}}

// parseFlags parses the options, returning the math library flag and the
// operands left after them.
func parseFlags(args []string) (bool, []string, error) {
	var math bool
	operands, err := optSet.Parse(args, func(opt rune, _ string) error {
		switch opt {
		case 'l':
			math = true
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	return math, operands, err
}

// Run reads the given files, then the standard input, and executes the bc
// program they hold. It exits with status one when a file cannot be read or
// the program fails while running, and with two when the input is invalid.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "bc", usage, optSet, args); done {
		return err
	}
	math, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "bc", err)
	}
	in := newInterp(ctx, writeErrWriter{w: p.Stdout}, p.Stderr)
	in.recoverable = p.interactive()
	if math {
		in.enableMath()
	}
	for _, file := range sources(operands) {
		if err := ctx.Err(); err != nil {
			return err
		}
		code, err := p.run(ctx, in, file)
		switch {
		case errors.Is(err, errStopped):
			return nil
		case err != nil:
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return p.fail(err)
		case code != 0:
			return &coreutils.ExitError{Code: code}
		}
	}
	return nil
}

// sources maps the operands to inputs, adding the standard input after them,
// which bc reads once every file has been, unless an operand already names it.
func sources(operands []string) []input.Input {
	files := input.List(operands)
	if len(operands) == 0 {
		return files
	}
	for _, file := range files {
		if file.Stdin {
			return files
		}
	}
	return append(files, input.Input{Stdin: true})
}

// run opens one input and executes it statement by statement, so that an
// interactive invocation answers each line before the next one is read. An
// inaccessible file operand ends the whole run, as the specification asks.
func (p *Prog) run(ctx context.Context, in *interp, file input.Input) (int, error) {
	r, err := input.Open(p.Runtime, ctx, file)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, ctxErr
		}
		return 0, &inputError{label: file.Label(), err: patherr.Unwrap(err)}
	}
	defer r.Close()
	in.label = label(file)
	code, err := in.run(r)
	if err != nil && !errors.Is(err, errStopped) {
		err = &inputError{label: file.Label(), err: err}
	}
	return code, err
}

// inputError is a failure of one input, which names it in the diagnostic.
type inputError struct {
	label string
	err   error
}

func (e *inputError) Error() string { return e.err.Error() }

func (e *inputError) Unwrap() error { return e.err }

type writeErrWriter struct {
	w io.Writer
}

func (w writeErrWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil {
		return n, &output.WriteError{Err: err}
	}
	return n, nil
}

func (w writeErrWriter) WriteString(s string) (int, error) {
	n, err := io.WriteString(w.w, s)
	if err != nil {
		return n, &output.WriteError{Err: err}
	}
	return n, nil
}

// fail reports a failure of the input or of the output, naming the input when
// the failure came from one, and returns the error to exit with.
func (p *Prog) fail(err error) error {
	if writeErr, ok := errors.AsType[*output.WriteError](err); ok {
		if inputErr, ok := errors.AsType[*inputError](err); ok {
			return stdopts.ReportWriteErrorf(p.Runtime, "bc", 1, writeErr.Err, "%s: %v", inputErr.label, inputErr.err)
		}
		return stdopts.ReportWriteErrorf(p.Runtime, "bc", 1, writeErr.Err, "%v", writeErr.Err)
	}
	if inputErr, ok := errors.AsType[*inputError](err); ok {
		stdopts.Errorf(p.Runtime, "bc", "%s: %v", inputErr.label, inputErr.err)
	} else {
		stdopts.Errorf(p.Runtime, "bc", "%v", err)
	}
	return &coreutils.ExitError{Code: 1, Err: err}
}

// interactive reports whether both ends of the conversation are terminals,
// which is what makes an invocation interactive.
func (p *Prog) interactive() bool {
	return p.Terminal(0) && p.Terminal(1)
}

// label names an input in the diagnostics, as the historical bc names the
// standard input "(standard_in)".
func label(file input.Input) string {
	if file.Stdin {
		return "(standard_in)"
	}
	return file.Name
}

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)

// usage describes what bc implements of the language.
const usage = `Usage: bc [OPTION]... [FILE]...
An arbitrary-precision calculator language.

The statements of each FILE are read and run in order, then those of the
standard input. An expression run as a statement prints its value, and the
scale, ibase and obase registers control the precision of the arithmetic
and the radix of the numbers read and written.

  -l
         define the math library functions s, c, a, l, e and j, and
         initialize scale to 20
` + stdopts.Tail
