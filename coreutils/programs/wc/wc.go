// Package wc implements the POSIX wc utility.
//
// It reads one or more input files, or the standard input when no operands
// are given, and writes the number of <newline> characters, words and bytes
// of each input. A total line is written when more than one file is given,
// and the --total option controls when.
//
// A word is a non-zero-length string of characters delimited by ASCII white
// space (space, tab, newline, vertical tab, form feed and carriage return).
// The -m option counts characters decoded as UTF-8, ignoring bytes that are
// not part of a valid encoding, as GNU wc does.
//
// The -c and -m options don't undo each other, following the GNU manual, so
// both the character and the byte counts are written when both are given.
//
// The -L option writes the length of the longest line. Like GNU wc in the C
// locale, the unit is the byte, not the UTF-8 character the -m option counts:
// every ASCII printable byte counts one column, a tab advances to the next
// multiple of 8 columns, a carriage return and a form feed also end a line,
// and a trailing line without a newline is counted. Bytes that aren't ASCII
// printable, like those of a multibyte character, count no columns. With
// more than one input, the maximum of the lengths, not their sum, is written.
package wc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/ctxio"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Prog is the wc core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run writes the number of <newline> characters, words and bytes of each
// input file to standard output, or only the counts the options select. The
// standard input is used when no file operands are given, and also when an
// operand is "-".
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "wc", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "wc", err)
	}
	if !opts.any() {
		opts.lines, opts.words, opts.bytes = true, true, true
	}

	inputs := make([]input.Input, 0, len(operands))
	for _, operand := range operands {
		inputs = append(inputs, input.New(operand))
	}
	if len(inputs) == 0 {
		inputs = append(inputs, input.Input{Stdin: true})
	}

	var total counts
	ok := true
	for _, in := range inputs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !in.Stdin && in.Name == "" {
			stdopts.Errorf(p.Runtime, "wc", "invalid zero-length file name")
			ok = false
			continue
		}
		got, dir, err := p.count(ctx, in, opts)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if dir && opts.total != totalOnly {
				if err := p.write(counts{}, in.Name, opts); err != nil {
					return err
				}
			}
			stdopts.Errorf(p.Runtime, "wc", "%s: %v", in.Label(), patherr.Unwrap(err))
			ok = false
			continue
		}
		if opts.total != totalOnly {
			if err := p.write(got, in.Name, opts); err != nil {
				return err
			}
		}
		total.add(got)
	}
	if p.writeTotal(opts, len(inputs)) {
		name := "total"
		if opts.total == totalOnly {
			name = ""
		}
		if err := p.write(total, name, opts); err != nil {
			return err
		}
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}

// writeTotal reports whether the line with cumulative counts is written for
// inputs inputs.
func (p *Prog) writeTotal(opts options, inputs int) bool {
	switch opts.total {
	case totalAlways, totalOnly:
		return true
	case totalNever:
		return false
	default:
		return inputs > 1
	}
}

// count reads in and returns its counts and whether it's a directory.
func (p *Prog) count(ctx context.Context, in input.Input, opts options) (counts, bool, error) {
	r, err := input.Open(p.Runtime, ctx, in)
	if err != nil {
		return counts{}, false, err
	}
	defer r.Close()

	s := scanner{opts: opts}
	err = s.readFrom(r)
	return s.c, isDirectory(r), err
}

// isDirectory reports whether r is an open directory.
func isDirectory(r io.ReadCloser) bool {
	c, ok := r.(ctxio.ReadCloser)
	if !ok {
		return false
	}
	f, ok := c.RC.(fs.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.IsDir()
}

// write writes a line with the requested counts, followed by name when it's
// not empty.
func (p *Prog) write(c counts, name string, opts options) error {
	var b strings.Builder
	fields := 0
	add := func(v int) {
		if fields > 0 {
			b.WriteByte(' ')
		}
		fields++
		b.WriteString(strconv.Itoa(v))
	}
	if opts.lines {
		add(c.lines)
	}
	if opts.words {
		add(c.words)
	}
	if opts.chars {
		add(c.chars)
	}
	if opts.bytes {
		add(c.bytes)
	}
	if opts.maxLine {
		add(c.maxLength)
	}
	if name != "" {
		if fields > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(name)
	}
	b.WriteByte('\n')
	if _, err := io.WriteString(p.Stdout, b.String()); err != nil {
		return &coreutils.ExitError{Code: 1, Err: err}
	}
	return nil
}

// optTotal is the rune the long-only --total option maps to. Having no short
// equivalent, it's kept above the bytes a group of short options can hold.
const optTotal rune = 0x100

// longOptions maps the long options of wc to the short ones they stand for.
var longOptions = map[string]rune{
	"bytes":           'c',
	"chars":           'm',
	"lines":           'l',
	"max-line-length": 'L',
	"total":           optTotal,
	"words":           'w',
}

// optSet describes the options of wc.
var optSet = getopt.Set{Valued: string(optTotal), Long: longOptions}

// usage describes the options of wc.
const usage = `Usage: wc [OPTION]... [FILE]...
Print newline, word, and byte counts for each FILE, and a total line if
more than one FILE is specified. A word is a non-zero-length sequence of
characters delimited by white space.

  -c, --bytes
         print byte counts
  -m, --chars
         print character counts
  -l, --lines
         print newline counts
  -w, --words
         print word counts
  -L, --max-line-length
         print the maximum display width
      --total=WHEN
         print a line with totals; WHEN can be: auto, always, only, or never
         (default: auto)
` + stdopts.Tail

// parseFlags parses the options and operands. Option parsing stops at the
// first operand or at "--". Following the GNU manual, options don't undo
// each other, so -c and -m together select both counts.
func parseFlags(args []string) (options, []string, error) {
	opts := options{total: totalAuto}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'c':
			opts.bytes = true
		case 'l':
			opts.lines = true
		case 'L':
			opts.maxLine = true
		case 'm':
			opts.chars = true
		case 'w':
			opts.words = true
		case optTotal:
			if err := opts.setTotal(value); err != nil {
				return err
			}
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

// A totalMode tells when the line with cumulative counts is written.
type totalMode int

const (
	totalAuto totalMode = iota
	totalAlways
	totalOnly
	totalNever
)

// setTotal applies the word --total stands for: when the line with cumulative
// counts is written.
func (o *options) setTotal(word string) error {
	switch word {
	case "auto":
		o.total = totalAuto
	case "always":
		o.total = totalAlways
	case "only":
		o.total = totalOnly
	case "never":
		o.total = totalNever
	default:
		return fmt.Errorf("invalid argument '%s' for '--total'", word)
	}
	return nil
}

// options holds which counts the -c, -l, -L, -m and -w options select, and
// when the total is written.
type options struct {
	lines, words, bytes, chars, maxLine bool
	total                               totalMode
}

// any reports whether any count is selected.
func (o options) any() bool {
	return o.lines || o.words || o.bytes || o.chars || o.maxLine
}

// counts holds the counts of one input.
type counts struct {
	lines, words, bytes, chars, maxLength int
}

// add adds the counts of another input to c. The maximum line length is the
// maximum of both, not the sum.
func (c *counts) add(other counts) {
	c.lines += other.lines
	c.words += other.words
	c.bytes += other.bytes
	c.chars += other.chars
	if other.maxLength > c.maxLength {
		c.maxLength = other.maxLength
	}
}

// scanner holds the counts of an input and the state carried between the
// chunks fed into it.
type scanner struct {
	opts    options
	c       counts
	inWord  bool
	lineLen int
}

// readFrom feeds the whole of r into the scanner. With -m, the bytes of a
// character split across reads are kept for the next one, so it's counted
// once.
func (s *scanner) readFrom(r io.Reader) error {
	buf := make([]byte, 128*1024)
	carry := 0
	for {
		n, err := r.Read(buf[carry:])
		n += carry
		end := n
		// At EOF or on error, the carry is fed as invalid bytes.
		if s.opts.chars && err == nil {
			end = completeRunes(buf[:n])
		}
		s.feed(buf[:end])
		carry = copy(buf, buf[end:n])
		if err != nil {
			if errors.Is(err, io.EOF) {
				s.endLine()
				return nil
			}
			return err
		}
	}
}

// feed updates the counts with a chunk of input. Only the counts selected
// are computed.
func (s *scanner) feed(p []byte) {
	s.c.bytes += len(p)
	if s.opts.chars {
		s.c.chars += runeCount(p)
	}
	if s.opts.maxLine {
		s.lineLengths(p)
	}
	if s.opts.lines {
		s.c.lines += bytes.Count(p, []byte{'\n'})
	}
	if s.opts.words {
		s.words(p)
	}
}

// highBits and lowBits are the repeating byte masks of the word scan.
const (
	highBits uint64 = 0x8080808080808080
	lowBits  uint64 = 0x7f7f7f7f7f7f7f7f
)

// words counts the starts of words in p: a byte that isn't white space
// following one that is.
func (s *scanner) words(p []byte) {
	prev := uint64(0)
	if !s.inWord {
		prev = 0x80
	}
	n := s.c.words
	for len(p) >= 8 {
		space := spaceBytes(binary.LittleEndian.Uint64(p))
		word := ^space & highBits
		starts := word & ((space << 8) | prev)
		n += int((starts >> 7) * 0x0101010101010101 >> 56)
		prev = (space >> 56) & 0x80
		p = p[8:]
	}
	in := prev == 0
	for _, b := range p {
		w := wordByte[b] == 1
		if w && !in {
			n++
		}
		in = w
	}
	s.c.words = n
	s.inWord = in
}

// spaceBytes marks with its high bit each byte of w that is ASCII white
// space, leaving non-ASCII bytes unmarked.
func spaceBytes(w uint64) uint64 {
	lo := w & lowBits
	inRange := ((lo | highBits) - 0x0909090909090909) &
		^((lo | highBits) - 0x0e0e0e0e0e0e0e0e) & highBits
	eqSpace := ^(((lo ^ 0x2020202020202020) | highBits) - 0x0101010101010101) & highBits
	return (inRange | eqSpace) & ^w & highBits
}

// wordByte maps each byte to 1 when it can be part of a word, and to 0 when
// it's white space.
var wordByte = func() (t [256]uint8) {
	for i := range t {
		if !isSpace(byte(i)) {
			t[i] = 1
		}
	}
	return t
}()

// runeCount counts the characters of p decoded as UTF-8, skipping encoding
// errors. It's utf8.RuneCount without its copy of p into a string, which
// allocates once p holds anything beyond ASCII.
func runeCount(p []byte) int {
	n := 0
	for i := 0; i < len(p); {
		if p[i] < utf8.RuneSelf {
			i++
			n++
			continue
		}
		_, size := utf8.DecodeRune(p[i:])
		if size == 1 {
			i++
			continue
		}
		i += size
		n++
	}
	return n
}

// completeRunes returns the length of the longest prefix of p that doesn't
// end with an incomplete UTF-8 encoding.
func completeRunes(p []byte) int {
	for i := len(p) - 1; i >= 0 && i >= len(p)-utf8.UTFMax+1; i-- {
		if utf8.RuneStart(p[i]) {
			if !utf8.FullRune(p[i:]) {
				return i
			}
			break
		}
	}
	return len(p)
}

// lineLengths folds the lengths of the lines in p into the maximum.
func (s *scanner) lineLengths(p []byte) {
	n, longest := s.lineLen, s.c.maxLength
	for _, b := range p {
		switch columns[b] {
		case colOne:
			n++
		case colNone:
		case colTab:
			n += 8 - n%8
		case colEnd:
			longest = max(longest, n)
			n = 0
		}
	}
	s.lineLen, s.c.maxLength = n, longest
}

// The classes of bytes by their effect on the line length.
const (
	colNone = iota
	colOne
	colTab
	colEnd
)

// columns maps each byte to its class: ASCII printable bytes count one
// column, a tab advances to the next multiple of 8, a newline, carriage
// return or form feed ends the line, and any other byte counts no columns.
var columns = func() (t [256]uint8) {
	for i := range t {
		switch b := byte(i); {
		case b == '\n', b == '\r', b == '\f':
			t[i] = colEnd
		case b == '\t':
			t[i] = colTab
		case isPrint(b):
			t[i] = colOne
		}
	}
	return t
}()

// endLine folds the current line length into the maximum and resets it.
func (s *scanner) endLine() {
	if s.lineLen > s.c.maxLength {
		s.c.maxLength = s.lineLen
	}
	s.lineLen = 0
}

// isSpace reports whether c is an ASCII white space character, the set
// isspace considers in the POSIX locale.
func isSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	default:
		return false
	}
}

// isPrint reports whether c is an ASCII printable character, the set isprint
// considers in the C locale.
func isPrint(c byte) bool {
	return ' ' <= c && c <= '~'
}

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)
