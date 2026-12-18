package digest

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// The format of the checksum lines seen until now. A line without the
// character which tells the input mode comes from a different convention, and
// GNU refuses to mix the two so that renaming a file with a leading blank
// can't change which file gets verified.
const (
	formatUnknown = iota - 1
	formatStandard
	formatReversed
)

// errCheckRead reports a checksum file that couldn't be read to its end.
var errCheckRead = errors.New("read error")

// checker verifies the checksum lines of a file, holding the counters which
// are reported once it was all read.
type checker struct {
	a    Algorithm
	rt   *coreutils.Runtime
	opts options

	// hexMin and hexMax bound the hexadecimal length of a line's digest:
	// one size for a fixed algorithm, any whole byte count for a
	// size-parameterized one.
	hexMin, hexMax int

	// reversed is shared by every checksum file of a run, like GNU keeps it.
	reversed int

	// What happened while reading the checksum file.
	misformatted int
	readFailures int
	mismatches   int
	valid        bool
	matched      bool
}

// verify reads the checksum lines of each operand and compares them with the
// digest of the files they name.
func (a Algorithm) verify(ctx context.Context, rt *coreutils.Runtime, opts options, operands []string) error {
	c := &checker{a: a, rt: rt, opts: opts, reversed: formatUnknown}
	if a.MaxSize > 0 {
		c.hexMin, c.hexMax = 2, 2*a.MaxSize
	} else {
		c.hexMin = 2 * a.New().Size()
		c.hexMax = c.hexMin
	}

	var failed bool
	for _, name := range operands {
		ok, err := c.file(ctx, name)
		if err != nil {
			return err
		}
		failed = failed || !ok
	}
	if failed {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// file verifies the checksum lines of a single operand, which is either a
// pathname or "-" for the standard input, and returns whether they all held.
func (c *checker) file(ctx context.Context, name string) (bool, error) {
	c.misformatted, c.readFailures, c.mismatches = 0, 0, 0
	c.valid, c.matched = false, false

	label, stdin := name, name == "-"
	if stdin {
		label = "standard input"
	}

	r, err := input.Open(c.rt, ctx, input.New(name))
	if err != nil {
		stdopts.Errorf(c.rt, c.a.Name, "%s: %v", label, patherr.Unwrap(err))
		return false, nil
	}
	defer r.Close()

	if err := c.lines(ctx, r, label, stdin); err != nil {
		if errors.Is(err, errCheckRead) {
			return false, nil
		}
		return false, err
	}
	return c.report(label), nil
}

// lines reads the checksum lines of r and verifies each one of them.
func (c *checker) lines(ctx context.Context, r io.Reader, label string, stdin bool) error {
	br := bufio.NewReader(r)
	for number := 1; ; number++ {
		line, err := br.ReadString('\n')
		atEOF := errors.Is(err, io.EOF)
		if err != nil && !atEOF {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			stdopts.Errorf(c.rt, c.a.Name, "%s: read error: %v", label, err)
			return errCheckRead
		}
		if line != "" {
			if err := c.verifyLine(ctx, label, number, line, stdin); err != nil {
				return err
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if atEOF {
			return nil
		}
	}
}

// verifyLine verifies a single line of a checksum file. Blank lines and
// comments are ignored, as GNU does.
func (c *checker) verifyLine(ctx context.Context, label string, number int, line string, stdin bool) error {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if line == "" || line[0] == '#' {
		return nil
	}

	e, ok := c.parseEntry(line)
	if !ok || (stdin && e.name == "-") {
		c.misformatted++
		if c.opts.warn {
			stdopts.Errorf(c.rt, c.a.Name, "%s: %d: improperly formatted %s checksum line",
				label, number, c.a.Tag)
		}
		return nil
	}
	c.valid = true

	// The file is hashed at the digest length the line declares, which is
	// why --length doesn't take part in the verification.
	sum, err := c.digestOf(ctx, e.name, e.size)
	switch {
	case err != nil && ctx.Err() != nil:
		return ctx.Err()
	case err != nil && errors.Is(err, fs.ErrNotExist) && c.opts.ignoreMissing:
		// A file which isn't there is skipped without any mention.
	case err != nil:
		stdopts.Errorf(c.rt, c.a.Name, "%s: %v", e.name, patherr.Unwrap(err))
		c.readFailures++
		if !c.opts.status {
			return c.statusf("%s: FAILED open or read", e.name)
		}
	case strings.EqualFold(e.sum, hex.EncodeToString(sum)):
		c.matched = true
		if !c.opts.status && !c.opts.quiet {
			return c.statusf("%s: OK", e.name)
		}
	default:
		c.mismatches++
		if !c.opts.status {
			return c.statusf("%s: FAILED", e.name)
		}
	}
	return nil
}

// digestOf returns the digest of a file named by a checksum line, at the
// size the line declares.
func (c *checker) digestOf(ctx context.Context, name string, size int) ([]byte, error) {
	r, err := input.Open(c.rt, ctx, input.New(name))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return c.a.digestStream(ctx, r, size)
}

// report writes the summary of a checksum file and returns whether every
// checksum it held was verified.
func (c *checker) report(label string) bool {
	if !c.valid {
		stdopts.Errorf(c.rt, c.a.Name, "%s: no properly formatted checksum lines found", label)
		return false
	}
	if !c.opts.status {
		if c.misformatted > 0 {
			c.warnf(c.misformatted, "line is improperly formatted",
				"lines are improperly formatted")
		}
		if c.readFailures > 0 {
			c.warnf(c.readFailures, "listed file could not be read",
				"listed files could not be read")
		}
		if c.mismatches > 0 {
			c.warnf(c.mismatches, "computed checksum did NOT match",
				"computed checksums did NOT match")
		}
		if c.opts.ignoreMissing && !c.matched {
			stdopts.Errorf(c.rt, c.a.Name, "%s: no file was verified", label)
		}
	}
	return c.matched && c.mismatches == 0 && c.readFailures == 0 &&
		(!c.opts.strict || c.misformatted == 0)
}

// statusf writes the status of a verified file to the standard output.
func (c *checker) statusf(format string, args ...any) error {
	if _, err := fmt.Fprintf(c.rt.Stdout, format+"\n", args...); err != nil {
		return stdopts.ReportWriteError(c.rt, c.a.Name, 1, err)
	}
	return nil
}

// warnf writes the diagnostic about a number of lines or files, in the singular
// or the plural form GNU uses.
func (c *checker) warnf(n int, singular, plural string) {
	warning := "WARNING: " + strconv.Itoa(n) + " " + plural
	if n == 1 {
		warning = "WARNING: 1 " + singular
	}
	stdopts.Errorf(c.rt, c.a.Name, "%s", warning)
}

// entry is a checksum line: the digest to compare, the size it declares,
// and the file it was taken from.
type entry struct {
	name string
	sum  string
	size int
}

// parseEntry splits a checksum line into its digest and file name. It takes both
// the format the utility writes, which tells the input mode after the digest,
// and the BSD-style format it writes with --tag.
func (c *checker) parseEntry(s string) (entry, bool) {
	s = strings.TrimLeft(s, " \t")

	// A line whose file name was escaped begins with a backslash.
	escaped := false
	if rest, ok := strings.CutPrefix(s, `\`); ok {
		s, escaped = rest, true
	}

	// A line holding the algorithm name is BSD-style; no other format can
	// begin with it, since a tag is never a valid digest prefix.
	if rest, ok := strings.CutPrefix(s, c.a.Tag); ok {
		return c.parseTagged(rest, escaped)
	}

	i := strings.IndexAny(s, " \t")
	if i < c.hexMin || i > c.hexMax || i%2 != 0 || i+1 >= len(s) {
		return entry{}, false
	}
	e := entry{sum: s[:i], size: i / 2}
	if !c.validHex(e.sum) {
		return entry{}, false
	}

	// What follows the blank which ends the digest starts with the mode
	// character, unless the line comes from the other convention.
	rest := s[i+1:]
	switch {
	case len(rest) == 1 || (rest[0] != ' ' && rest[0] != '*'):
		if c.reversed == formatStandard {
			return entry{}, false
		}
		c.reversed = formatReversed
		e.name = rest
	default:
		if c.reversed != formatReversed {
			c.reversed = formatStandard
			rest = rest[1:]
		}
		e.name = rest
	}

	if escaped {
		name, ok := unescapeName(e.name)
		if !ok {
			return entry{}, false
		}
		e.name = name
	}
	return e, true
}

// parseTagged takes what follows the algorithm name of a BSD-style line. A
// size-parameterized algorithm may carry the digest length in a "-bits"
// suffix, as in "BLAKE2b-256"; its name alone declares the maximum.
func (c *checker) parseTagged(rest string, escaped bool) (entry, bool) {
	bits := 0
	if c.a.MaxSize > 0 {
		bits = 8 * c.a.MaxSize
		if after, ok := strings.CutPrefix(rest, "-"); ok {
			var found bool
			if bits, after, found = cutBits(after, bits); !found {
				return entry{}, false
			}
			rest = after
		}
	}

	name, ok := strings.CutPrefix(strings.TrimPrefix(rest, " "), "(")
	if !ok {
		return entry{}, false
	}
	e, ok := c.parseBSDEntry(name, escaped)
	if !ok || bits > 0 && len(e.sum)*4 != bits {
		return entry{}, false
	}
	return e, true
}

// cutBits takes the decimal bit length which starts s, a multiple of 8 up to
// max, and returns what follows it.
func cutBits(s string, max int) (bits int, rest string, ok bool) {
	end := strings.IndexFunc(s, func(r rune) bool {
		return r < '0' || r > '9'
	})
	if end < 0 {
		end = len(s)
	}
	if end == 0 {
		return 0, s, false
	}
	n, err := strconv.Atoi(s[:end])
	if err != nil || n%8 != 0 || n < 8 || n > max {
		return 0, s, false
	}
	return n, s[end:], true
}

// parseBSDEntry splits what follows the "(" of a BSD-style line, which holds the
// file name up to its last ")", and the digest which follows the "=".
func (c *checker) parseBSDEntry(s string, escaped bool) (entry, bool) {
	end := strings.LastIndexByte(s, ')')
	if end < 0 {
		return entry{}, false
	}

	rest, ok := strings.CutPrefix(strings.TrimLeft(s[end+1:], " \t"), "=")
	if !ok {
		return entry{}, false
	}
	e := entry{name: s[:end], sum: strings.TrimLeft(rest, " \t")}
	if !c.validHex(e.sum) {
		return entry{}, false
	}
	e.size = len(e.sum) / 2

	if escaped {
		name, ok := unescapeName(e.name)
		if !ok {
			return entry{}, false
		}
		e.name = name
	}
	return e, true
}

// unescapeName translates the escape sequences of a file name written by the
// utility. A name where a backslash is followed by anything other than the
// characters it escapes, or which ends with one, is invalid.
func unescapeName(s string) (string, bool) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch {
		case i == len(s):
			return "", false
		case s[i] == 'n':
			b.WriteByte('\n')
		case s[i] == 'r':
			b.WriteByte('\r')
		case s[i] == '\\':
			b.WriteByte('\\')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// validHex reports whether s holds a whole number of hex bytes within the
// digest sizes the checker takes.
func (c *checker) validHex(s string) bool {
	if len(s) < c.hexMin || len(s) > c.hexMax || len(s)%2 != 0 {
		return false
	}
	for i := range len(s) {
		switch ch := s[i]; {
		case ch >= '0' && ch <= '9', ch >= 'a' && ch <= 'f', ch >= 'A' && ch <= 'F':
		default:
			return false
		}
	}
	return true
}
