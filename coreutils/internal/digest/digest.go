// Package digest provides shared checksum behavior: digest output and
// verification for md5sum, b2sum, sha1sum, the sha*sum family and shasum,
// plus the context-checked stream reader and BSD/System V 16-bit checksums
// used by sum and cksum.
package digest

import (
	"context"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"maps"
	"strconv"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Algorithm is a checksum algorithm, as implemented by a {prog}sum utility.
type Algorithm struct {
	// Name is the program name, used on diagnostic messages.
	Name string

	// Tag is the algorithm name of a BSD-style line, like the "MD5" of
	// "MD5 (file) = d41d8cd98f00b204e9800998ecf8427e".
	Tag string

	// New returns a new hash of the algorithm. Fixed-size algorithms
	// declare it; size-parameterized ones declare NewSize instead.
	New func() hash.Hash

	// NewSize returns a new hash of the algorithm, writing a digest of the
	// given number of bytes, bounded by MaxSize.
	NewSize func(size int) (hash.Hash, error)

	// MaxSize is the largest digest size NewSize takes, in bytes. Zero
	// means the algorithm has one fixed size.
	MaxSize int

	// SizeOptions are the options the utility adds to the shared ones,
	// which may choose the digest size of the run.
	SizeOptions []SizeOption

	// Usage is the text the utility writes for --help. The shared usage of
	// the {prog}sum utilities is used when it's empty.
	Usage string
}

// SizeOption is one of the options an algorithm's utility adds to the
// shared ones, like the --length of b2sum, which may set the digest size
// of the run.
type SizeOption struct {
	// Long is the name of the long option, without the dashes.
	Long string

	// Short is the option's character, which the long form stands for. An
	// option without a short character holds a rune above 0x200, out of
	// the range the shared long-only options use.
	Short rune

	// Valued tells whether the option takes an argument.
	Valued bool

	// Set takes the argument of the option and may adjust the digest size,
	// in bytes, which the run hashes with. Its error is reported as a
	// usage error.
	Set func(size *int, value string) error
}

// chunkSize is how many bytes of an input are read at a time, which is also
// how often the context is checked while reading.
const chunkSize = 32 * 1024

// Stream feeds every chunk of r to write, returning the number of bytes read
// and checking ctx as it goes.
func Stream(ctx context.Context, r io.Reader, write func([]byte)) (int64, error) {
	var size int64
	buf := make([]byte, chunkSize)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, readErr := r.Read(buf)
		write(buf[:n])
		size += int64(n)
		if readErr != nil {
			// Only a plain io.EOF ends the input: an error which merely has it
			// in its chain stands for input cut short, which must not pass for
			// a checksum of everything there was.
			if readErr == io.EOF {
				return size, nil
			}
			return 0, readErr
		}
	}
}

// Run writes the digest of each operand to the standard output, or verifies
// the checksum lines read from them when -c is given. The standard input is
// used when no operand is given, and also when an operand is "-".
//
// It returns a [*coreutils.ExitError] when an operand failed, and the context
// error when ctx is done.
func (a Algorithm) Run(ctx context.Context, rt *coreutils.Runtime, args []string) error {
	usage := a.Usage
	if usage == "" {
		usage = Usage(a.Name)
	}
	if done, err := stdopts.Check(rt, a.Name, usage, a.flagSet(), args); done {
		return err
	}
	opts, operands, err := a.parseFlags(args)
	if err != nil {
		return stdopts.UsageError(rt, a.Name, err)
	}
	if err := opts.validate(); err != nil {
		return stdopts.UsageError(rt, a.Name, err)
	}
	if len(operands) == 0 {
		operands = []string{"-"}
	}
	if opts.check {
		return a.verify(ctx, rt, opts, operands)
	}
	return a.digests(ctx, rt, opts, operands)
}

// digests writes a line with the digest of each operand, holding on failure so
// that every operand is still attempted.
func (a Algorithm) digests(ctx context.Context, rt *coreutils.Runtime, opts options, operands []string) error {
	var failed bool
	for _, name := range operands {
		r, err := input.Open(rt, ctx, input.New(name))
		if err != nil {
			a.report(rt, name, err)
			failed = true
			continue
		}
		sum, err := a.digestStream(ctx, r, opts.size)
		r.Close()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			a.report(rt, name, err)
			failed = true
			continue
		}
		if _, err := io.WriteString(rt.Stdout, a.line(opts, name, sum)); err != nil {
			stdopts.Errorf(rt, a.Name, "write error: %v", err)
			return &coreutils.ExitError{Code: 1, Err: err}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if failed {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// digestStream returns the digest of r of the wanted size, holding it as
// long as ctx isn't done.
func (a Algorithm) digestStream(ctx context.Context, r io.Reader, size int) ([]byte, error) {
	h, err := a.newHash(size)
	if err != nil {
		return nil, err
	}
	if _, err := Stream(ctx, r, func(b []byte) { h.Write(b) }); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// newHash returns a hash writing digests of size bytes. The fixed-size
// algorithms ignore it, and a size of zero means the default: the maximum.
func (a Algorithm) newHash(size int) (hash.Hash, error) {
	if a.NewSize == nil {
		return a.New(), nil
	}
	if size == 0 {
		size = a.MaxSize
	}
	return a.NewSize(size)
}

// line returns the line the utility writes for the digest of a file name.
func (a Algorithm) line(opts options, name string, sum []byte) string {
	delim := "\n"
	if opts.zero {
		delim = "\x00"
	}

	// A file name holding a backslash or a line break is escaped, which needs
	// the line to end with a newline: --zero writes the name as it is, like
	// GNU does.
	escaped := !opts.zero && problematicChars(name)
	if escaped {
		name = nameEscaper.Replace(name)
	}

	var b strings.Builder
	b.Grow(len(name) + len(sum)*2 + 8)
	if escaped {
		// The leading backslash tells the whole line is escaped.
		b.WriteByte('\\')
	}
	if opts.tag {
		b.WriteString(a.Tag)
		// A size-parameterized algorithm tells a digest shorter than the
		// maximum apart in the name, writing "BLAKE2b-256" for the
		// 256-bit one.
		if a.MaxSize > 0 && opts.size < a.MaxSize {
			b.WriteRune('-')
			b.WriteString(strconv.Itoa(opts.size * 8))
		}
		b.WriteString(" (")
		b.WriteString(name)
		b.WriteString(") = ")
		b.WriteString(hex.EncodeToString(sum))
		b.WriteString(delim)
		return b.String()
	}

	// The character between the digest and the name tells the input mode. It
	// only ever changes the output: reading is always done as bytes are.
	mode := ' '
	if opts.binary {
		mode = '*'
	}
	b.WriteString(hex.EncodeToString(sum))
	b.WriteRune(' ')
	b.WriteRune(mode)
	b.WriteString(name)
	b.WriteString(delim)
	return b.String()
}

// report writes the diagnostic of an operand that couldn't be digested.
func (a Algorithm) report(rt *coreutils.Runtime, name string, err error) {
	stdopts.Errorf(rt, a.Name, "%s: %v", name, patherr.Unwrap(err))
}

// nameEscaper translates the characters which are escaped on output.
var nameEscaper = strings.NewReplacer(`\`, `\\`, "\n", `\n`, "\r", `\r`)

// problematicChars reports whether a file name holds characters which have to
// be escaped for the lines it appears in to be parsed back.
func problematicChars(s string) bool {
	return strings.ContainsAny(s, "\\\n\r")
}

// options holds what the options of the utility select.
type options struct {
	check         bool
	binary        bool
	tag           bool
	zero          bool
	ignoreMissing bool
	quiet         bool
	status        bool
	strict        bool
	warn          bool

	// modeSet tells whether -b or -t was given, which GNU takes as a conflict
	// with both -c and --tag.
	modeSet bool

	// size is the digest size of the run, in bytes, for a
	// size-parameterized algorithm.
	size int
}

// longOptions maps the long options of the utility to the short ones they
// stand for. The ones without a short equivalent map to runes above the bytes
// a group of options can hold, keeping them out of the short syntax.
var longOptions = map[string]rune{
	"binary":         'b',
	"check":          'c',
	"ignore-missing": optIgnoreMissing,
	"quiet":          optQuiet,
	"status":         optStatus,
	"strict":         optStrict,
	"tag":            optTag,
	"text":           't',
	"warn":           'w',
	"zero":           'z',
}

// The long options which have no short equivalent.
const (
	optIgnoreMissing = 0x100 + iota
	optQuiet
	optStatus
	optStrict
	optTag
)

// optSet describes the options of the {prog}sum utilities.
var optSet = getopt.Set{Long: longOptions}

// flagSet describes the options of the utility, the shared ones plus the
// extras, over a copy which leaves the shared set untouched.
func (a Algorithm) flagSet() getopt.Set {
	if len(a.SizeOptions) == 0 {
		return optSet
	}
	set := optSet
	long := make(map[string]rune, len(longOptions)+len(a.SizeOptions))
	maps.Copy(long, longOptions)
	for _, o := range a.SizeOptions {
		long[o.Long] = o.Short
		if o.Valued {
			set.Valued += string(o.Short)
		}
	}
	set.Long = long
	return set
}

// Usage returns the usage text of the {prog}sum utility named prog.
func Usage(prog string) string {
	return `Usage: ` + prog + ` [OPTION]... [FILE]...
Print or check checksums.

With no FILE, or when FILE is -, read standard input.

  -b, --binary
         read in binary mode
  -c, --check
         read checksums from the FILES and check them
      --ignore-missing
         don't fail or report status for missing files
      --quiet
         don't print OK for each successfully verified file
      --status
         don't output anything, status code shows success
      --strict
         exit non-zero for improperly formatted checksum lines
      --tag
         create a BSD-style checksum
  -t, --text
         read in text mode (default)
  -w, --warn
         warn about improperly formatted checksum lines
  -z, --zero
         end each output line with NUL, not newline
` + stdopts.Tail
}

// validate reports the options which GNU refuses to take together.
func (o options) validate() error {
	switch {
	case o.zero && o.check:
		return errors.New("the --zero option is not supported when verifying checksums")
	case o.tag && o.check:
		return errors.New("the --tag option is meaningless when verifying checksums")
	case o.modeSet && o.check:
		return errors.New("the --binary and --text options are meaningless when verifying checksums")
	case o.ignoreMissing && !o.check:
		return errors.New("the --ignore-missing option is meaningful only when verifying checksums")
	case o.status && !o.check:
		return errors.New("the --status option is meaningful only when verifying checksums")
	case o.warn && !o.check:
		return errors.New("the --warn option is meaningful only when verifying checksums")
	case o.quiet && !o.check:
		return errors.New("the --quiet option is meaningful only when verifying checksums")
	case o.strict && !o.check:
		return errors.New("the --strict option is meaningful only when verifying checksums")
	case o.tag && o.modeSet && !o.binary:
		return errors.New("--tag does not support --text mode")
	}
	return nil
}

// parseFlags parses the options and operands. Option parsing stops at the
// first operand or at "--".
func (a Algorithm) parseFlags(args []string) (options, []string, error) {
	opts := options{size: a.MaxSize}
	operands, err := a.flagSet().Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'b':
			opts.binary, opts.modeSet = true, true
		case 'c':
			opts.check = true
		case 't':
			opts.binary, opts.modeSet = false, true
		case 'w':
			opts.status, opts.quiet = false, false
			opts.warn = true
		case 'z':
			opts.zero = true
		case optIgnoreMissing:
			opts.ignoreMissing = true
		case optQuiet:
			opts.status, opts.warn = false, false
			opts.quiet = true
		case optStatus:
			opts.warn, opts.quiet = false, false
			opts.status = true
		case optStrict:
			opts.strict = true
		case optTag:
			opts.tag = true
		default:
			return a.setExtra(&opts, opt, value)
		}
		return nil
	})
	if err != nil {
		return options{}, nil, err
	}
	return opts, operands, nil
}

// setExtra applies an option which isn't one of the shared ones.
func (a Algorithm) setExtra(opts *options, opt rune, value string) error {
	for _, o := range a.SizeOptions {
		if o.Short == opt {
			if o.Set != nil {
				return o.Set(&opts.size, value)
			}
			return nil
		}
	}
	return getopt.InvalidOption(opt)
}
