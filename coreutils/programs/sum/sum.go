// Package sum implements the GNU sum utility.
//
// It writes a 16-bit checksum and a block count for each operand to the
// standard output, with the BSD algorithm and 1024-byte blocks by default and
// the System V algorithm with 512-byte blocks when -s selects it. The standard
// input is used when no operand is given, and also when an operand is "-".
package sum

import (
	"context"
	"fmt"
	"io"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/digest"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Prog is the sum core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run writes the checksum and the block count of each operand, with the
// algorithm the options select. Long operations are interrupted when ctx is
// done, returning the context error as it is.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "sum", usage, optSet, args); done {
		return err
	}
	a, operands, err := parseFlags(args)
	if err != nil {
		stdopts.Errorf(p.Runtime, "sum", "%v", err)
		stdopts.TryHelp(p.Runtime, "sum")
		return &coreutils.ExitError{Code: 1}
	}
	// The name is left out only when no operand was given, so that an
	// explicit "-" names the standard input like the files do.
	unnamed := len(operands) == 0
	if unnamed {
		operands = []string{"-"}
	}
	var failed bool
	for _, name := range operands {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := p.checksum(ctx, a, name, unnamed)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			stdopts.Errorf(p.Runtime, "sum", "%s: %v", name, patherr.Unwrap(err))
			failed = true
			continue
		}
		if _, err := io.WriteString(p.Stdout, line); err != nil {
			stdopts.Errorf(p.Runtime, "sum", "write error: %v", err)
			return &coreutils.ExitError{Code: 1, Err: err}
		}
	}
	if failed {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// line pads and counts the fields the way the algorithm's own output does.
func line(a digest.Legacy, checksum uint32, size int64, name string, unnamed bool) string {
	format := "%d %d"
	if a.Padded {
		format = "%05d %5d"
	}
	line := fmt.Sprintf(format, checksum, a.Blocks(size))
	if !unnamed {
		line += " " + name
	}
	return line + "\n"
}

// GNU gives -r no long form, so only System V has one.
var longOptions = map[string]rune{"sysv": 's'}

var optSet = getopt.Set{Long: longOptions}

const usage = `Usage: sum [OPTION]... [FILE]...
Print a 16-bit checksum and a block count for each FILE.

With no FILE, or when FILE is -, read standard input.

  -r
         use the BSD algorithm, counting 1024-byte blocks (the default)
  -s, --sysv
         use the System V algorithm, counting 512-byte blocks
` + stdopts.Tail

// The last of -r and -s decides, as GNU keeps it.
func parseFlags(args []string) (digest.Legacy, []string, error) {
	a := digest.BSD
	operands, err := optSet.Parse(args, func(opt rune, _ string) error {
		switch opt {
		case 'r':
			a = digest.BSD
		case 's':
			a = digest.SysV
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return digest.Legacy{}, nil, err
	}
	return a, operands, nil
}

func (p *Prog) checksum(ctx context.Context, a digest.Legacy, name string, unnamed bool) (string, error) {
	r, err := input.Open(p.Runtime, ctx, input.New(name))
	if err != nil {
		return "", err
	}
	checksum, size, err := a.Sum(ctx, r)
	if closeErr := r.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return "", err
	}
	return line(a, checksum, size, name, unnamed), nil
}

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)
