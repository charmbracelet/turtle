// Package tty implements the POSIX tty utility.
//
// The terminal state and its name come from the file behind the runtime's
// standard input, so an in-memory input is never a terminal. The name is
// resolved the way ttyname does on the Unix systems, by the link kept for
// the descriptor or the /dev entry carrying its device number, and is
// never recovered on Windows, where the answer is simply that there's no
// terminal.
package tty

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Prog is the tty core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run writes the name of the terminal on the standard input, or the
// not-a-tty message, unless the output is suppressed. It exits with 0 when
// the input is a terminal, 1 when it isn't, 2 on a usage error, 3 on a
// write error, and 4 when the name of a terminal cannot be determined.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "tty", usage, optSet, args); done {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	silent, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "tty", err)
	}
	tty, name := p.resolve(!silent)
	switch {
	case !tty:
		return p.report(notATty, silent, 1)
	case silent:
		// The status is all that's asked for, as GNU does, so the
		// name is not looked up and can't be found missing.
		return nil
	case name == "":
		err := errors.New("cannot determine terminal name")
		stdopts.Errorf(p.Runtime, "tty", "%v", err)
		return &coreutils.ExitError{Code: 4, Err: err}
	default:
		return p.report(name, silent, 0)
	}
}

// notATty is the message written when the standard input isn't a terminal.
const notATty = "not a tty"

// looksLikeTTY reports whether a /dev pathname is one of the names the
// systems give to terminals: the tty and pty devices, and the pts slaves.
func looksLikeTTY(path string) bool {
	name := strings.TrimPrefix(path, "/dev/")
	if name == path {
		return false
	}
	if rest, ok := strings.CutPrefix(name, "pts/"); ok {
		return rest != "" && !strings.Contains(rest, "/")
	}
	return !strings.Contains(name, "/") &&
		(strings.HasPrefix(name, "tty") || strings.HasPrefix(name, "pty"))
}

// chooseTTYName picks the first of the matching /dev pathnames that looks
// like a terminal, falling back to the first match when none does.
func chooseTTYName(paths []string) string {
	for _, path := range paths {
		if looksLikeTTY(path) {
			return path
		}
	}
	if len(paths) > 0 {
		return paths[0]
	}
	return ""
}

// report writes line to the standard output, unless silent, and returns
// the error for the exit status it answers with; a write failure exits
// with 3, and a zero status returns nil.
func (p *Prog) report(line string, silent bool, status int) error {
	if !silent {
		if _, err := io.WriteString(p.Stdout, line+"\n"); err != nil {
			return &coreutils.ExitError{Code: 3, Err: err}
		}
	}
	if status != 0 {
		return &coreutils.ExitError{Code: status}
	}
	return nil
}

// parseFlags returns whether the output is suppressed, rejecting the
// operands tty doesn't take.
func parseFlags(args []string) (bool, error) {
	silent := false
	operands, err := optSet.Parse(args, func(opt rune, _ string) error {
		switch opt {
		case 's':
			silent = true
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	if len(operands) > 0 {
		return false, fmt.Errorf("extra operand '%s'", operands[0])
	}
	return silent, nil
}

// optSet describes the options of tty.
var optSet = getopt.Set{Long: map[string]rune{
	"silent": 's',
	"quiet":  's',
}}

// usage describes the options of tty.
const usage = `Usage: tty [OPTION]...
Print the file name of the terminal connected to standard input.

  -s
      --silent
      --quiet
         print nothing, only return an exit status
` + stdopts.Tail

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)
