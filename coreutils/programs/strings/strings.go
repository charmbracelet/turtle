// Package strings implements the POSIX strings utility.
package strings

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Prog is the strings core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run writes printable strings found in the input files.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "strings", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		stdopts.Errorf(p.Runtime, "strings", "%v", err)
		stdopts.TryHelp(p.Runtime, "strings")
		return &coreutils.ExitError{Code: 1}
	}
	if len(operands) == 0 {
		operands = []string{"-"}
	}
	w := output.Stdout(p.Runtime, "strings")
	return w.Finish(1, p.run(ctx, w, opts, operands))
}

// run writes the strings of each operand to w, returning write errors
// unreported. A failed operand is reported and skipped, with exit status 1
// when any operand failed.
func (p *Prog) run(ctx context.Context, w *output.Writer, opts options, operands []string) error {
	ok := true
	for _, name := range operands {
		if err := ctx.Err(); err != nil {
			return err
		}
		in := input.New(name)
		r, err := input.Open(p.Runtime, ctx, in)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			w.Errorf("%s: %v", name, patherr.Unwrap(err))
			ok = false
			continue
		}
		sc := &scanner{w: w, opts: opts, label: in.Label()}
		err = sc.copy(r)
		if cerr := r.Close(); err == nil {
			err = cerr
		}
		switch {
		case err == nil:
		case errors.As(err, new(*output.WriteError)):
			return err
		case ctx.Err() != nil:
			return ctx.Err()
		default:
			w.Errorf("%s: %v", name, patherr.Unwrap(err))
			ok = false
		}
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// scanner finds the printable runs of one input. It holds a run only until it
// is long enough to print, and writes the rest of it as it comes.
type scanner struct {
	w       *output.Writer
	opts    options
	label   string
	off     int64  // offset of the next byte to scan
	start   int64  // offset of the current run
	count   int    // runes in the current run
	pending []byte // the current run, while shorter than the minimum
	scratch []byte
}

// copy scans r to its end, returning the first read or write error.
func (s *scanner) copy(r io.Reader) error {
	buf := make([]byte, 64*1024)
	var n int // bytes carried over: the start of a rune cut by the block
	for {
		m, err := r.Read(buf[n:])
		n += m
		eof := err != nil
		done, werr := s.scan(buf[:n], eof)
		if werr != nil {
			return werr
		}
		n = copy(buf, buf[done:n])
		if eof {
			if werr := s.end(nil); werr != nil {
				return werr
			}
			if err == io.EOF {
				err = nil
			}
			return err
		}
	}
}

// asciiPrint marks the printable ASCII bytes, which are one byte each and
// need no decoding.
var asciiPrint = func() (table [256]bool) {
	for c := ' '; c < 0x7f; c++ {
		table[c] = true
	}
	return table
}()

// scan scans the complete runes of data, all of it when final, and returns
// how many bytes it took.
func (s *scanner) scan(data []byte, final bool) (int, error) {
	seg := 0 // start in data of the run part not yet written or pending
	i := 0
	for i < len(data) {
		c := data[i]
		if c < utf8.RuneSelf {
			if !asciiPrint[c] {
				if s.count > 0 {
					if err := s.end(data[seg:i]); err != nil {
						return 0, err
					}
				}
				i++
				continue
			}
			j := i + 1
			for j < len(data) && asciiPrint[data[j]] {
				j++
			}
			if s.count == 0 {
				s.start, seg = s.off+int64(i), i
			}
			if err := s.asciiRun(j - i); err != nil {
				return 0, err
			}
			i = j
			continue
		}
		if !final && !utf8.FullRune(data[i:]) {
			break
		}
		r, size := utf8.DecodeRune(data[i:])
		printable := r != utf8.RuneError && unicode.IsPrint(r)
		switch {
		case printable:
			if s.count == 0 {
				s.start, seg = s.off+int64(i), i
			}
			s.count++
			if s.count == s.opts.minLength {
				if err := s.header(); err != nil {
					return 0, err
				}
				if _, err := s.w.Write(s.pending); err != nil {
					return 0, err
				}
				s.pending = s.pending[:0]
			}
		case s.count > 0:
			if err := s.end(data[seg:i]); err != nil {
				return 0, err
			}
		}
		i += size
	}
	if s.count > 0 {
		if err := s.spill(data[seg:i]); err != nil {
			return 0, err
		}
	}
	s.off += int64(i)
	return i, nil
}

// asciiRun counts n bytes of printable ASCII in the current run, writing the
// header and held bytes once the run reaches the minimum.
func (s *scanner) asciiRun(n int) error {
	was := s.count
	s.count += n
	if was < s.opts.minLength && s.count >= s.opts.minLength {
		if err := s.header(); err != nil {
			return err
		}
		if _, err := s.w.Write(s.pending); err != nil {
			return err
		}
		s.pending = s.pending[:0]
	}
	return nil
}

// spill takes b, the next part of the current run: it's written once the run
// is long enough to print, and held until then.
func (s *scanner) spill(b []byte) error {
	if s.count < s.opts.minLength {
		s.pending = append(s.pending, b...)
		return nil
	}
	_, err := s.w.Write(b)
	return err
}

// end ends the current run with tail, its last part.
func (s *scanner) end(tail []byte) error {
	if s.count >= s.opts.minLength {
		if _, err := s.w.Write(tail); err != nil {
			return err
		}
		if err := s.w.WriteByte('\n'); err != nil {
			return err
		}
	}
	s.count = 0
	s.pending = s.pending[:0]
	return nil
}

// header writes what comes before a run: the file name and the offset, as
// the options ask.
func (s *scanner) header() error {
	if !s.opts.printFileNames && s.opts.offset == 0 {
		return nil
	}
	b := s.scratch[:0]
	if s.opts.printFileNames {
		b = append(b, s.label...)
		b = append(b, ": "...)
	}
	if s.opts.offset != 0 {
		b = strconv.AppendUint(b, uint64(s.start), offsetBase(s.opts.offset))
		b = append(b, ' ')
	}
	s.scratch = b
	_, err := s.w.Write(b)
	return err
}

type options struct {
	minLength      int
	offset         byte
	printFileNames bool
}

// optSet describes the options of strings.
var optSet = getopt.Set{
	Valued: "nt",
	Long: map[string]rune{
		"all":             'a',
		"bytes":           'n',
		"print-file-name": 'f',
		"radix":           't',
	},
}

// usage describes the options of strings.
const usage = `Usage: strings [OPTION]... [FILE]...
Print the sequences of printable characters of at least 4 bytes each found
in the given files, or the standard input when no file is given.

  -a, --all
         scan the whole file, not only the loaded data segments
  -f, --print-file-name
         print the file name before each string
  -n, --bytes=MIN
         print strings of at least MIN bytes (default 4)
  -o
         print the offsets in octal, like -t o
  -t, --radix=RADIX
         print the offsets in the given radix: d (decimal), o (octal) or
         x (hexadecimal)
` + stdopts.Tail

func parseFlags(args []string) (options, []string, error) {
	opts := options{minLength: 4}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'a':
		case 'f':
			opts.printFileNames = true
		case 'n':
			n, err := parseMinLength(value)
			if err != nil {
				return err
			}
			opts.minLength = n
		case 'o':
			opts.offset = 'o'
		case 't':
			if len(value) != 1 || (value[0] != 'd' && value[0] != 'o' && value[0] != 'x') {
				return errors.New("invalid format type")
			}
			opts.offset = value[0]
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return options{}, nil, err
	}
	return opts, operands, nil
}

// maxMinLength is the largest minimum string length GNU strings accepts.
const maxMinLength = 1<<32 - 2

// parseMinLength parses the minimum string length like GNU strings: leading
// blanks, an optional '+', and a C-style base prefix are accepted.
func parseMinLength(value string) (int, error) {
	s := strings.TrimLeft(value, " \t\n\v\f\r")
	s = strings.TrimPrefix(s, "+")
	base := 10
	switch {
	case strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X"):
		base, s = 16, s[2:]
	case strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B"):
		base, s = 2, s[2:]
	case strings.HasPrefix(s, "0"):
		base, s = 8, s[1:]
	}
	n, err := strconv.ParseUint(s, base, 64)
	if err != nil || n < 1 || n > maxMinLength || int64(int(n)) != int64(n) {
		return 0, errors.New("invalid minimum string length")
	}
	return int(n), nil
}

func offsetBase(format byte) int {
	switch format {
	case 'd':
		return 10
	case 'o':
		return 8
	default:
		return 16
	}
}

var _ coreutils.Program = (*Prog)(nil)
