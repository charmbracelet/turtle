// Package stdopts implements the --help and --version options common to the
// core utilities, as described by the "Common options" section of the GNU
// Coreutils manual.
package stdopts

import (
	"errors"
	"fmt"
	"io"
	"maps"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
)

// The runes which --help and --version map to. They're kept well above the
// range where a utility holds its long-only options.
const (
	help rune = 0x10000 + iota
	version
)

// errDone stops the parsing once the usage or version was written.
var errDone = errors.New("standard option handled")

// Tail is the closing pair of the --help and --version entries every usage
// text ends with.
const Tail = `      --help
         display this help and exit
      --version
         output version information and exit
`

// VersionText returns the version text a utility writes for --version.
func VersionText(prog string) string {
	return fmt.Sprintf("%s (charm.land/turtle/coreutils) %s\nhttps://charm.land/turtle\n",
		prog, coreutils.Version)
}

// UsageError reports err as a diagnostic on the standard error of rt, with
// the program name and the try-help hint, and returns the exit error for
// it.
func UsageError(rt *coreutils.Runtime, prog string, err error) error {
	Errorf(rt, prog, "%v", err)
	TryHelp(rt, prog)
	return &coreutils.ExitError{Code: 2}
}

// SigpipeStatus is the exit status for a utility terminated by a broken pipe
// (128 + SIGPIPE), matching POSIX shells and GNU utilities.
const SigpipeStatus = 128 + 13

// WriteExitError returns an [*coreutils.ExitError] for a write failure, using
// [SigpipeStatus] for broken pipes and code otherwise.
func WriteExitError(code int, err error) error {
	if err == nil {
		return nil
	}
	if IsBrokenPipe(err) {
		return &coreutils.ExitError{Code: SigpipeStatus, Err: err}
	}
	return &coreutils.ExitError{Code: code, Err: err}
}

// ReportWriteError reports a failed write to rt.Stderr as "prog: write error: ..."
// and returns an [*coreutils.ExitError] with code. For a broken pipe it prints
// nothing and returns exit status [SigpipeStatus], matching GNU utilities
// killed by SIGPIPE.
func ReportWriteError(rt *coreutils.Runtime, prog string, code int, err error) error {
	return ReportWriteErrorf(rt, prog, code, err, "write error: %v", err)
}

// ReportWriteErrorf is like [ReportWriteError] for utilities whose non-pipe
// write diagnostic uses a custom format.
func ReportWriteErrorf(rt *coreutils.Runtime, prog string, code int, err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	if !IsBrokenPipe(err) {
		Errorf(rt, prog, format, args...)
	}
	return WriteExitError(code, err)
}

// Errorf writes a diagnostic to the standard error of rt, prefixed with
// the program name.
func Errorf(rt *coreutils.Runtime, prog, format string, args ...any) {
	if rt.Stderr == nil {
		return
	}
	fmt.Fprintf(rt.Stderr, prog+": "+format+"\n", args...)
}

// Check reports whether args ask for --help or --version, parsing them with
// set so the option-arguments of the utility are skipped, and an unknown
// long option or a missing option argument stops the scan. When one of the
// two is found, before any operand, its text is written to the standard
// output of rt, and Check reports done as true, with a nil error for the
// successful exit it asks for, or the write failure wrapped in an
// [*coreutils.ExitError] (with [SigpipeStatus] on a broken pipe and status 1
// otherwise).
//
// Everything else is ignored here, including the options the utility may
// reject later: it parses the arguments again and reports them as usual.
func Check(rt *coreutils.Runtime, prog, usage string, set getopt.Set, args []string) (done bool, err error) {
	long := make(map[string]rune, len(set.Long)+2)
	maps.Copy(long, set.Long)
	long["help"], long["version"] = help, version
	set.Long = long

	var out string
	_, _ = set.Parse(args, func(opt rune, _ string) error {
		switch opt {
		case help:
			out = usage
		case version:
			out = VersionText(prog)
		default:
			return nil
		}
		return errDone
	})
	if out == "" {
		return false, nil
	}
	if _, err := io.WriteString(rt.Stdout, out); err != nil {
		return true, WriteExitError(1, err)
	}
	return true, nil
}

// TryHelp writes to the standard error the hint which follows the usage
// errors of a utility, as the GNU utilities do: invalid options, missing
// option arguments and missing or extra operands.
func TryHelp(rt *coreutils.Runtime, prog string) {
	fmt.Fprintf(rt.Stderr, "Try '%s --help' for more information.\n", prog)
}
