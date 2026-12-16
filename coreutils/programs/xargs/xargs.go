// Package xargs implements the POSIX xargs utility.
//
// It reads arguments from the standard input or the file of the -a option,
// delimited by unquoted blanks, newlines, null bytes or a given delimiter,
// and invokes the utility operand with them, in groups that fit the count
// and length limits given by the options.
//
// The GNU extensions are supported as well: -0 (--null), -a (--arg-file),
// -d (--delimiter), --replace, --max-lines, --max-args, --max-chars, --eof,
// --no-run-if-empty, --interactive, --exit and --verbose. The -P
// (--max-procs), -o (--open-tty), --show-limits and --process-slot-var
// options are not implemented.
package xargs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/numparse"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// maxLen is the largest command line length supported. It's the default
// limit, and the cap of the -s option, which POSIX only requires to support
// values up to {LINE_MAX}.
const maxLen = 1 << 20

// lineMax is the command line length used when -n is given without -s, as
// the -n option requires.
const lineMax = 2048

// Prog is the xargs core utility.
type Prog struct {
	*coreutils.Runtime

	// tty reads the responses of the -p option. It defaults to /dev/tty,
	// opened on first use, and can be replaced by tests.
	tty io.Reader
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run invokes the utility operand with the arguments read from the input
// source, as many per invocation as the options allow. The utility defaults
// to echo, and an invocation that exits with 255 or 125 stops the
// processing, as do the utilities that cannot be run at all.
//
// Invocations stop when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "xargs", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		stdopts.Errorf(p.Runtime, "xargs", "%v", err)
		if p.Stderr != nil {
			stdopts.TryHelp(p.Runtime, "xargs")
		}
		return &coreutils.ExitError{Code: 2}
	}
	if p.Exec == nil {
		stdopts.Errorf(p.Runtime, "xargs", "no command execution available")
		return &coreutils.ExitError{Code: 1}
	}
	if !opts.argGiven || opts.argFile == "-" {
		if p.Stdin == nil {
			stdopts.Errorf(p.Runtime, "xargs", "no standard input available")
			return &coreutils.ExitError{Code: 1}
		}
	}
	utility := "echo"
	if len(operands) > 0 {
		utility, operands = operands[0], operands[1:]
	}

	in, err := input.Open(p.Runtime, ctx, input.New(inputArg(opts)))
	if err != nil {
		stdopts.Errorf(p.Runtime, "xargs", "%s: %v", inputName(opts), patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1}
	}
	defer in.Close()

	c := &command{prog: p, utility: utility, initial: operands, opts: opts, ok: true}
	build := c.buildGroups
	if opts.replstr != "" {
		build = c.buildReplace
	}
	if err := build(ctx, newTokenizer(in, opts)); err != nil {
		return err
	}
	if !c.ok {
		return &coreutils.ExitError{Code: 123}
	}
	return nil
}

// command assembles the command lines from the input items and runs each
// as soon as it's complete, so the input is never held in memory at once.
type command struct {
	prog    *Prog
	utility string
	initial []string
	opts    options
	ok      bool // whether every invocation exited with status 0
}

// buildReplace runs a command line per item, with the -I replacements made
// in the initial arguments.
func (c *command) buildReplace(ctx context.Context, tok *tokenizer) error {
	read := false
	for {
		item, err := c.next(ctx, tok)
		if errors.Is(err, io.EOF) {
			return c.runEmpty(ctx, read)
		}
		if err != nil {
			return err
		}
		read = true
		arg := string(item)
		args, replaced := replaceArgs(c.initial, c.opts.replstr, arg)
		if !replaced {
			args = append(args, arg)
		}
		if cmdLen(c.utility, args) >= c.opts.size {
			return c.fail("argument line too long")
		}
		if err := c.run(ctx, args); err != nil {
			return err
		}
	}
}

// buildGroups runs the items in groups bounded by -n, -L and -s. A command
// line that can't be assembled stops the processing after the earlier ones
// have run.
func (c *command) buildGroups(ctx context.Context, tok *tokenizer) error {
	limit := max(c.opts.maxArgs, c.opts.maxLines)
	g := &group{room: c.opts.size - cmdLen(c.utility, c.initial)}
	read := false
	for {
		item, err := c.next(ctx, tok)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		read = true
		if n := len(g.ends); n > 0 && !g.fits(item) {
			// -x fails a group smaller than the -n or -L count while
			// items remain.
			if c.opts.exitIfBig() && limit > 0 && n < limit {
				return c.fail("command line too long")
			}
			if err := c.run(ctx, g.args(c.initial)); err != nil {
				return err
			}
		}
		if !g.fits(item) {
			return c.fail("argument line too long")
		}
		g.add(item)
		if limit > 0 && len(g.ends) == limit {
			if err := c.run(ctx, g.args(c.initial)); err != nil {
				return err
			}
		}
	}
	if len(g.ends) > 0 {
		return c.run(ctx, g.args(c.initial))
	}
	return c.runEmpty(ctx, read)
}

// group gathers the items of a command line.
type group struct {
	data   []byte // the items, back to back
	ends   []int  // where each item ends in data
	length int    // the command line length the items take
	room   int    // the command line length left for the items
}

func (g *group) fits(item []byte) bool {
	return g.length+len(item)+1 < g.room
}

func (g *group) add(item []byte) {
	g.data = append(g.data, item...)
	g.ends = append(g.ends, len(g.data))
	g.length += len(item) + 1
}

// args returns initial followed by the items, and empties g.
func (g *group) args(initial []string) []string {
	args := append(make([]string, 0, len(initial)+len(g.ends)), initial...)
	// One string per group, sliced per item: one allocation per group, not per item.
	s, start := string(g.data), 0
	for _, end := range g.ends {
		args, start = append(args, s[start:end]), end
	}
	g.data, g.ends, g.length = g.data[:0], g.ends[:0], 0
	return args
}

// next returns the next item, or io.EOF at the end of the input.
func (c *command) next(ctx context.Context, tok *tokenizer) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	item, err := tok.Next()
	switch {
	case err == nil || errors.Is(err, io.EOF):
		return item, err
	case ctx.Err() != nil:
		return nil, ctx.Err()
	default:
		return nil, c.fail(fmt.Sprintf("%s: %v", inputName(c.opts), patherr.Unwrap(err)))
	}
}

// runEmpty runs the utility once with no extra arguments when no items
// were read, unless -r is given.
func (c *command) runEmpty(ctx context.Context, read bool) error {
	switch {
	case read || c.opts.noRun:
		return nil
	case cmdLen(c.utility, c.initial) >= c.opts.size:
		return c.fail("argument line too long")
	default:
		return c.run(ctx, slices.Clone(c.initial))
	}
}

// fail reports a command line that can't be assembled or read.
func (c *command) fail(msg string) error {
	stdopts.Errorf(c.prog.Runtime, "xargs", "%s", msg)
	return &coreutils.ExitError{Code: 1}
}

// run invokes the utility with args, after tracing and prompting as the
// options require. An invocation that exits with 255 or 125, or that can't
// be run at all, stops the processing with the error returned.
func (c *command) run(ctx context.Context, args []string) error {
	p, utility := c.prog, c.utility
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.opts.trace || c.opts.prompt {
		p.trace(utility, args, c.opts.prompt)
	}
	if c.opts.prompt {
		yes, err := p.ask()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			return c.fail(err.Error())
		}
		if !yes {
			return nil
		}
	}
	status, err := p.Exec(ctx, coreutils.ExecOpts{Name: utility, Args: args, Env: p.EnvList()})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		stdopts.Errorf(p.Runtime, "xargs", "%s: %v", utility, err)
		return &coreutils.ExitError{Code: status}
	}
	switch status {
	case 0:
	case 125:
		// An exit status of 125 means the utility was terminated by a
		// signal, so like 255 it stops the processing.
		stdopts.Errorf(p.Runtime, "xargs", "%s exited with status 125", utility)
		return &coreutils.ExitError{Code: 125}
	case 255:
		stdopts.Errorf(p.Runtime, "xargs", "%s exited with status 255", utility)
		return &coreutils.ExitError{Code: 124}
	default:
		c.ok = false
	}
	return nil
}

// trace writes the command about to be invoked to the standard error,
// followed by the prompt of the -p option when given.
func (p *Prog) trace(utility string, args []string, prompt bool) {
	if p.Stderr == nil {
		return
	}
	line := strings.Join(append([]string{utility}, args...), " ")
	if prompt {
		line += " ?..."
	}
	fmt.Fprintln(p.Stderr, line)
}

// ask reads a response for the -p option from /dev/tty, reporting whether
// it's affirmative. In the POSIX locale, an affirmative response is one
// starting with a <y> or <Y>.
func (p *Prog) ask() (bool, error) {
	if p.tty == nil {
		tty, err := os.Open(ttyPath())
		if err != nil {
			return false, err
		}
		p.tty = tty
	}
	line, err := readLine(p.tty)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return len(line) > 0 && (line[0] == 'y' || line[0] == 'Y'), nil
}

// ttyPath is the file the -p responses are read from.
func ttyPath() string {
	if runtime.GOOS == "windows" {
		return "CONIN$"
	}
	return "/dev/tty"
}

// readLine reads a single line, without its <newline>.
func readLine(r io.Reader) ([]byte, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n > 0 {
			if b[0] == '\n' {
				return line, nil
			}
			line = append(line, b[0])
		}
		if err != nil {
			return line, err
		}
	}
}

// inputArg returns the input source operand: the file of the -a option, or
// "-" for the standard input.
func inputArg(opts options) string {
	if !opts.argGiven {
		return "-"
	}
	return opts.argFile
}

// inputName returns the name the input source has in diagnostics.
func inputName(opts options) string {
	if name := inputArg(opts); name != "-" {
		return name
	}
	return "standard input"
}

// options holds the parsed command line options.
type options struct {
	eof      string // -E, "" when disabled
	zero     bool   // -0
	argFile  string // -a, "-" meaning the standard input
	argGiven bool   // whether -a was given, so an empty name is a name
	delimSet bool   // -d, also set (and zero cleared) by the last of the two
	delim    byte   // -d
	replstr  string // -I
	maxLines int    // -L
	maxArgs  int    // -n
	prompt   bool   // -p
	noRun    bool   // -r
	size     int    // -s
	trace    bool   // -t
	exit     bool   // -x, given explicitly
}

// exitIfBig reports whether xargs terminates when a constructed command
// line doesn't fit, which -x requires and -I implies.
func (o options) exitIfBig() bool {
	return o.exit || o.replstr != ""
}

// The long options --eof, --replace and --max-lines take an optional
// option-argument, which the short forms -E, -I and -L require. The long
// forms have no short equivalent with those semantics, so they map to
// pseudo-runes kept above the bytes a group of short options can hold.
const (
	optEof      rune = 0x100 + iota // --eof[=eof-str]
	optReplace                      // --replace[=replace-str]
	optMaxLines                     // --max-lines[=max-lines]
)

// longOptions maps the long options of xargs to the short ones they stand
// for.
var longOptions = map[string]rune{
	"null":            '0',
	"arg-file":        'a',
	"delimiter":       'd',
	"eof":             optEof,
	"replace":         optReplace,
	"max-lines":       optMaxLines,
	"max-args":        'n',
	"interactive":     'p',
	"no-run-if-empty": 'r',
	"max-chars":       's',
	"verbose":         't',
	"exit":            'x',
}

// optSet describes the options of xargs.
var optSet = getopt.Set{
	Valued:   "aEdILns",
	Optional: string(optEof) + string(optReplace) + string(optMaxLines),
	InOrder:  true,
	Long:     longOptions,
}

// usage describes the options of xargs.
const usage = `Usage: xargs [OPTION]... [COMMAND [INITIAL-ARG]...]
Run COMMAND with arguments read from the input; the utility defaults to echo.

  -0, --null
         items are separated by a null character, not whitespace
  -a, --arg-file=FILE
         read the items from FILE instead of the standard input
  -d, --delimiter=CHARACTER
         items are separated by CHARACTER, not whitespace
  -E, --eof[=EOF-STR]
         set the logical end-of-file string; an empty string disables it
  -I, --replace=R
         replace R in the initial arguments with each input item; R defaults to
         {}
  -L, --max-lines=MAX-LINES
         use at most MAX-LINES non-blank input lines per command line
  -n, --max-args=MAX-ARGS
         use at most MAX-ARGS arguments per command line
  -p, --interactive
         prompt before running each command line
  -r, --no-run-if-empty
         do not run the utility when the input holds no items
  -s, --max-chars=MAX-CHARS
         limit each command line to MAX-CHARS characters
  -t, --verbose
         print each command line before running it
  -x, --exit
         exit when a command line exceeds the size limit
` + stdopts.Tail

// parseFlags parses the options and operands. The -I, -L and -n options are
// mutually exclusive, and the last one given wins. Option parsing stops at
// the first operand, the utility to invoke, or at "--".
func parseFlags(args []string) (options, []string, error) {
	var sizeSet bool
	opts := options{size: maxLen}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'E', optEof:
			opts.eof = value
		case 'I', optReplace:
			if opt == optReplace && value == "" {
				// The option-argument of --replace is optional,
				// defaulting to "{}".
				value = "{}"
			}
			if value == "" {
				return errors.New("value for -I option should not be empty")
			}
			opts.replstr = value
			opts.maxArgs, opts.maxLines = 0, 0
		case 'L', optMaxLines:
			if opt == optMaxLines && value == "" {
				// The option-argument of --max-lines is optional,
				// defaulting to one line.
				value = "1"
			}
			n, err := parseNumber(optName(opt), value)
			if err != nil {
				return err
			}
			opts.maxLines = n
			opts.replstr, opts.maxArgs = "", 0
		case 'n':
			n, err := parseNumber(optName(opt), value)
			if err != nil {
				return err
			}
			opts.maxArgs = n
			opts.replstr, opts.maxLines = "", 0
		case 'p':
			opts.prompt = true
		case 'r':
			opts.noRun = true
		case 's':
			n, err := parseSize(value)
			if err != nil {
				return err
			}
			opts.size, sizeSet = n, true
		case 't':
			opts.trace = true
		case 'x':
			opts.exit = true
		case '0':
			opts.zero, opts.delimSet = true, false
		case 'a':
			opts.argFile, opts.argGiven = value, true
		case 'd':
			d, err := parseDelim(value)
			if err != nil {
				return err
			}
			opts.delimSet, opts.delim, opts.zero = true, d, false
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if !sizeSet && opts.maxArgs > 0 {
		opts.size = lineMax
	}
	return opts, operands, err
}

// optName returns the name an option has in the option-argument diagnostics.
func optName(opt rune) string {
	switch opt {
	case optMaxLines:
		return "--max-lines"
	case 'n':
		return "-n"
	default:
		return "-" + string(opt)
	}
}

// parseNumber parses the option-argument of the -L and -n options: a
// positive decimal integer.
func parseNumber(name, value string) (int, error) {
	n, err := parseDigits(value)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("value for %s option should be a positive integer", name)
	}
	return n, nil
}

// parseSize parses the option-argument of the -s option: a positive decimal
// integer, with values larger than the largest one supported capped to it,
// as POSIX requires.
func parseSize(value string) (int, error) {
	n, err := parseDigits(value)
	if err != nil {
		return 0, errors.New("value for -s option should be a positive integer")
	}
	if n < 1 {
		return 0, errors.New("value for -s option should be a positive integer")
	}
	return min(n, maxLen), nil
}

// parseDigits parses a positive decimal integer, returning the largest
// integer when the digits don't fit in one.
func parseDigits(value string) (int, error) {
	if !numparse.AllDigits(value) {
		return 0, errors.New("not a number")
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		var numErr *strconv.NumError
		if errors.As(err, &numErr) && numErr.Err == strconv.ErrRange {
			return n, nil
		}
		return 0, err
	}
	return n, nil
}

// replaceArgs returns a copy of the initial arguments, with every
// occurrence of replstr replaced with item, and reports whether any was.
func replaceArgs(initial []string, replstr, item string) ([]string, bool) {
	dst := make([]string, 0, len(initial)+1)
	replaced := false
	for _, arg := range initial {
		if strings.Contains(arg, replstr) {
			arg = strings.ReplaceAll(arg, replstr, item)
			replaced = true
		}
		dst = append(dst, arg)
	}
	return dst, replaced
}

// cmdLen returns the length of a command line: the size in bytes of the
// utility name and each argument, including a null byte terminator for each
// of them.
func cmdLen(utility string, args []string) int {
	n := len(utility) + 1
	for _, arg := range args {
		n += len(arg) + 1
	}
	return n
}

// parseDelim parses the option-argument of the -d option: a single
// character, or a backslash escape understood as the printf command
// understands them. Multibyte characters are not supported.
func parseDelim(value string) (byte, error) {
	if len(value) == 1 {
		return value[0], nil
	}
	if len(value) > 1 && value[0] == '\\' {
		if b, err := parseEscape(value); err == nil {
			return b, nil
		}
	}
	return 0, errors.New("value for -d option should be a single character or an escape sequence")
}

// parseEscape parses a backslash escape sequence: the single-character
// escapes, or an octal or hexadecimal character code.
func parseEscape(value string) (byte, error) {
	invalid := fmt.Errorf("invalid escape sequence %s in the -d option value", value)
	if len(value) == 2 {
		switch value[1] {
		case 'a':
			return '\a', nil
		case 'b':
			return '\b', nil
		case 'f':
			return '\f', nil
		case 'n':
			return '\n', nil
		case 'r':
			return '\r', nil
		case 't':
			return '\t', nil
		case 'v':
			return '\v', nil
		case '\\':
			return '\\', nil
		}
	}
	digits := value[1:]
	base := 8
	if value[1] == 'x' {
		digits = value[2:]
		base = 16
	}
	if digits == "" {
		return 0, invalid
	}
	for i := 0; i < len(digits); i++ {
		if !isDigit(digits[i], base) {
			return 0, invalid
		}
	}
	n, err := strconv.ParseUint(digits, base, 8)
	if err != nil {
		return 0, invalid
	}
	return byte(n), nil
}

// isDigit reports whether c is a digit of the given base.
func isDigit(c byte, base int) bool {
	switch {
	case c >= '0' && c <= '9':
		return int(c-'0') < base
	case base == 16 && c >= 'a' && c <= 'f':
		return true
	case base == 16 && c >= 'A' && c <= 'F':
		return true
	default:
		return false
	}
}

var _ coreutils.Program = (*Prog)(nil)
