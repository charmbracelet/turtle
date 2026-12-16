// Package fold implements the POSIX fold utility.
//
// It folds the lines of the given files, breaking them with newlines so that
// no output line exceeds the given width, counted in bytes with -b or in
// column positions otherwise. The standard input is used when no operands are
// given, and also when an operand is "-".
package fold

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
)

// Prog is the fold core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run folds the lines of the given files and writes them to the standard
// output. In column mode, backspaces decrement the column, down to zero,
// carriage returns reset it to zero, and tabs advance it to the next multiple
// of 8; each other character counts as one column. A line is never broken in
// the middle of a character.
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "fold", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "fold", err)
	}

	inputs := make([]input.Input, 0, len(operands))
	for _, operand := range operands {
		inputs = append(inputs, input.New(operand))
	}
	if len(inputs) == 0 {
		inputs = append(inputs, input.Input{Stdin: true})
	}

	w := output.Stdout(p.Runtime, "fold")
	return w.Finish(1, input.Each(ctx, p.Runtime, w, inputs, func(r io.ReadCloser, _ input.Input) error {
		return p.fold(ctx, w, r, opts)
	}))
}

// fold folds the lines of a single input.
func (p *Prog) fold(ctx context.Context, w *output.Writer, r io.Reader, opts options) error {
	nl := []byte{'\n'}
	var seg []byte
	return textutil.Each(ctx, r, '\n', func(rec []byte) (err error) {
		seg, err = p.foldLine(w, seg[:0], bytes.TrimSuffix(rec, nl), opts, bytes.HasSuffix(rec, nl))
		return err
	})
}

// foldLine writes a line broken into segments of at most the given width.
// seg is the buffer the segments are built in, returned for the next line.
func (p *Prog) foldLine(w *output.Writer, seg, line []byte, opts options, terminated bool) ([]byte, error) {
	col := 0
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRune(line[i:])
		// Place the character, breaking the line as needed. It's retried on
		// the new line, as its width may depend on the column it lands on.
		for {
			next := adjustColumn(col, r, size, opts.bytes)
			if next <= opts.width {
				col = next
				break
			}
			if opts.spaces {
				if end, ok := lastBlank(seg); ok {
					// Break after the last blank of the segment.
					if err := writeSegment(w, seg[:end], true); err != nil {
						return seg, err
					}
					seg = append(seg[:0], seg[end:]...)
					col = segmentColumns(seg, opts.bytes)
					continue
				}
			}
			if len(seg) == 0 {
				// A character wider than the whole line is never split.
				col = next
				break
			}
			if err := writeSegment(w, seg, true); err != nil {
				return seg, err
			}
			seg = seg[:0]
			col = 0
		}
		seg = append(seg, line[i:i+size]...)
		i += size
	}
	return seg, writeSegment(w, seg, terminated)
}

// adjustColumn returns the column the cursor lands on after the character,
// from column col. In bytes mode, each byte of the character counts.
func adjustColumn(col int, r rune, size int, countBytes bool) int {
	if countBytes {
		return col + size
	}
	switch r {
	case '\b':
		if col > 0 {
			col--
		}
		return col
	case '\r':
		return 0
	case '\t':
		return col + 8 - col%8
	default:
		return col + 1
	}
}

// segmentColumns returns the column a segment leaves the cursor on.
func segmentColumns(seg []byte, countBytes bool) int {
	col := 0
	for i := 0; i < len(seg); {
		r, size := utf8.DecodeRune(seg[i:])
		col = adjustColumn(col, r, size, countBytes)
		i += size
	}
	return col
}

// lastBlank returns the offset just past the last blank of a segment,
// reporting whether it has one.
func lastBlank(seg []byte) (int, bool) {
	end := 0
	for i, c := range seg {
		if c == ' ' || c == '\t' {
			end = i + 1
		}
	}
	return end, end != 0
}

// writeSegment writes a segment to w, followed by a newline when it ends a
// line.
func writeSegment(w *output.Writer, seg []byte, newline bool) error {
	if _, err := w.Write(seg); err != nil || !newline {
		return err
	}
	return w.WriteByte('\n')
}

// options holds the parsed command line options.
type options struct {
	bytes  bool
	spaces bool
	width  int
}

// longOptions maps the long options of fold to the short ones they stand for.
var longOptions = map[string]rune{
	"bytes":  'b',
	"spaces": 's',
	"width":  'w',
}

// optSet describes the options of fold.
var optSet = getopt.Set{Valued: "w", Long: longOptions}

// usage describes the options of fold.
const usage = `Usage: fold [OPTION]... [FILE]...
Wrap input lines to fit in specified width.

Writes each FILE ('-' means standard input), or standard input if none are
given, to standard output, breaking lines so that no output line is wider
than the limit, 80 columns by default.

  -b, --bytes
         count bytes rather than columns
  -s, --spaces
         break at word boundaries, after the last blank
  -w, --width=WIDTH
         use WIDTH columns instead of 80
` + stdopts.Tail

// parseFlags parses the command line options. Option parsing stops at the
// first operand or at "--".
func parseFlags(args []string) (options, []string, error) {
	opts := options{width: 80}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'b':
			opts.bytes = true
		case 's':
			opts.spaces = true
		case 'w':
			width, err := parseWidth(value)
			if err != nil {
				return err
			}
			opts.width = width
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	return opts, operands, err
}

// parseWidth parses a positive decimal width.
func parseWidth(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("invalid width: '%s'", s)
	}
	return n, nil
}

var _ coreutils.Program = (*Prog)(nil)
