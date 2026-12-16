// Package fmt implements the GNU fmt utility.
//
// It reflows the paragraphs of the given files, joining and splitting their
// lines so they fit a maximum width, and writes the result to the standard
// output. The standard input is used when no operands are given, and also
// when an operand is "-".
package fmt

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
)

// Prog is the fmt core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run refills the paragraphs of the given files and writes them to the
// standard output. Each paragraph is filled like fmt.c does: the break after
// every word is costed by how far the line falls from the goal, plus the
// penalties and bonuses for breaking at, or next to, a sentence boundary,
// and the cheapest overall path is chosen. Blank lines and a change of
// indentation delimit paragraphs, except in the crown margin and tagged
// paragraph modes of -c and -t, tabs are expanded to eight-column stops on
// input and re-introduced in the spacing on output, and, unless -u is given,
// the spacing between words of the same line is preserved. Filled lines
// always end with a newline; a line passed through by -p keeps its own
// ending. As in fmt.c, a paragraph past 1000 words or 5000 bytes is
// written in pieces, so memory stays bounded.
//
// Reading is interrupted when ctx is done, and the context error is
// returned. Processing and emitting a paragraph check ctx as well.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "fmt", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return p.optionError(err)
	}

	out := output.Stdout(p.Runtime, "fmt")
	var status error
	for _, in := range input.List(operands) {
		if err := ctx.Err(); err != nil {
			return out.Finish(1, err)
		}
		if !in.Stdin && in.Name == "" {
			out.Errorf("invalid zero-length file name")
			status = &coreutils.ExitError{Code: 1}
			continue
		}
		if err := p.fillFile(ctx, in, out, opts); err != nil {
			switch {
			case errors.As(err, new(*output.WriteError)):
				return out.Finish(1, err)
			case ctx.Err() != nil:
				return out.Finish(1, ctx.Err())
			default:
				out.Errorf("%s: %v", in.Label(), patherr.Unwrap(err))
				status = &coreutils.ExitError{Code: 1}
			}
		}
	}
	return out.Finish(1, status)
}

// optionError reports a parse failure with GNU's wording and status: the
// numeric diagnostics die with status 1 and no hint, a misplaced -WIDTH
// keeps the try-help hint but also exits 1, and everything else is the
// usual usage error.
func (p *Prog) optionError(err error) error {
	var h1 hint1Error
	var s1 status1Error
	switch {
	case errors.As(err, &h1):
		stdopts.Errorf(p.Runtime, "fmt", "%v", err)
		stdopts.TryHelp(p.Runtime, "fmt")
		return &coreutils.ExitError{Code: 1, Err: err}
	case errors.As(err, &s1):
		stdopts.Errorf(p.Runtime, "fmt", "%v", err)
		return &coreutils.ExitError{Code: 1, Err: err}
	default:
		return stdopts.UsageError(p.Runtime, "fmt", err)
	}
}

func (p *Prog) fillFile(
	ctx context.Context, in input.Input, out *output.Writer, opts options,
) error {
	r, err := input.Open(p.Runtime, ctx, in)
	if err != nil {
		return err
	}

	f := &filler{ctx: ctx, opts: opts, out: out}
	nl := []byte{'\n'}
	err = textutil.Each(ctx, r, '\n', func(rec []byte) error {
		if bytes.IndexByte(rec, '\t') >= 0 {
			f.tabs = true
		}
		return f.line(bytes.TrimSuffix(rec, nl), bytes.HasSuffix(rec, nl))
	})
	if err == nil {
		err = f.flush()
	}
	if cerr := r.Close(); err == nil && cerr != nil {
		err = cerr
	}
	return err
}

// filler accumulates the current paragraph and writes the filled lines,
// counting indents in columns: the filled lines hang at the body head,
// which only -c and -t move away from the first line's own head.
type filler struct {
	ctx          context.Context
	opts         options
	out          *output.Writer
	tabs         bool
	prefixIndent int
	active       bool
	state        int
	key          string
	base         string
	head         string
	body         string
	other        int
	words        []word
	wordBytes    int    // the bytes of the words' text
	seam         int    // the length of the last line a cap flush wrote
	buf          []byte // the line being written
	best         []best
}

// word is one word of a paragraph, with the flags and the following space
// that filling and output need.
type word struct {
	text   string
	chars  int
	space  int
	period bool
	punct  bool
	paren  bool
	final  bool
}

// line feeds one input line to the filler. A split paragraph stays pending
// until the next line arrives, which is when the look-ahead lets fmt.c
// emit it.
func (f *filler) line(rec []byte, terminated bool) error {
	if f.opts.splitOnly && f.active {
		if err := f.flush(); err != nil {
			return err
		}
	}
	expanded := expandTabs(string(rec))
	ws, rest := leadingBlanks(expanded)
	if rest == "" {
		if err := f.flush(); err != nil {
			return err
		}
		switch {
		case f.opts.prefixSet && f.opts.prefix == "" && len(ws) >= f.opts.prefixLead:
			// copy_rest rebuilds the blanks through put_space, which
			// reaches the lead clamp and closes the line.
			col := 0
			b := f.putSpaces(f.buf[:0], &col, f.opts.prefixLead)
			return f.emitLine(append(b, '\n'))
		case f.opts.prefixSet && !terminated:
			return nil
		default:
			return f.emitLine(append(f.buf[:0], '\n'))
		}
	}
	head := ws
	if f.opts.prefixSet {
		if matched, ok := f.opts.matchPrefix(ws, rest); !ok {
			if err := f.flush(); err != nil {
				return err
			}
			blankTail := matched == len(f.opts.prefix) &&
				countBlanks(rest[matched:]) == len(rest)-matched
			return f.copyRest(
				string(rec), len(ws), matched, blankTail,
				terminated || blankTail,
			)
		}
		head += f.opts.prefix
		rest = rest[len(f.opts.prefix):]
		n := countBlanks(rest)
		if n == len(rest) {
			if err := f.flush(); err != nil {
				return err
			}
			return f.emitLine(append(append(f.buf[:0], head...), '\n'))
		}
		head += rest[:n]
		rest = rest[n:]
	}
	if f.active {
		if f.state == 1 && (f.opts.crown || f.opts.tagged) {
			if err := f.takeSecond(ws, head); err != nil {
				return err
			}
		} else if head != f.body {
			if err := f.flush(); err != nil {
				return err
			}
			f.start(ws, head)
		}
		return f.addWords(rest, runeLen(head))
	}
	f.start(ws, head)
	return f.addWords(rest, runeLen(head))
}

// copyRest writes a line that failed the prefix, as copy_rest does: the
// blanks are rebuilt up to the prefix indent, clamped to the trimmed lead
// when the prefix itself came out empty, the matched prefix characters
// follow, and the rest of the line goes out as it came. When the blanks
// already reached the end of input they had been consumed by get_prefix
// and are not re-emitted.
func (f *filler) copyRest(rec string, wsCol, matched int, blankTail, nl bool) error {
	_, wsBytes := blankSpan(rec)
	o := &f.opts
	next := wsCol
	if o.prefixSet && o.prefix == "" && o.prefixLead < wsCol {
		next = o.prefixLead
	}
	col := 0
	b := f.putSpaces(f.buf[:0], &col, next)
	b = append(b, o.prefix[:matched]...)
	col += matched
	if !blankTail {
		b = f.putSpaces(b, &col, wsCol+matched-col)
		b = append(b, rec[wsBytes+matched:]...)
	}
	if nl {
		b = append(b, '\n')
	}
	return f.emitLine(b)
}

func commonPrefix(s, p string) int {
	i := 0
	for i < len(p) && i < len(s) && s[i] == p[i] {
		i++
	}
	return i
}

// blankSpan returns the column and the byte length of the leading blanks
// of a raw line, counting a tab up to its eight-column stop.
func blankSpan(rec string) (int, int) {
	col, n := 0, 0
	for n < len(rec) {
		switch rec[n] {
		case ' ':
			col++
		case '\t':
			col = (col/tabStops + 1) * tabStops
		default:
			return col, n
		}
		n++
	}
	return col, n
}

func (f *filler) start(ws, head string) {
	f.active = true
	f.state = 1
	f.key = ""
	f.base = ""
	f.prefixIndent = 0
	switch {
	case f.opts.prefixSet && f.opts.prefix != "":
		f.key = ws
		f.prefixIndent = len(ws)
		f.base = ws + f.opts.prefix
	case f.opts.prefixSet:
		// The prefix came out empty: get_prefix clamps the recorded
		// indent to its lead, which put_line then rebuilds first.
		f.prefixIndent = f.opts.prefixLead
	}
	f.head = head
	f.body = head
	f.seam = 0
}

// takeSecond attaches the second line of a crown or tagged paragraph, the
// only two whose indentation may differ. A crown line always joins. A
// tagged line joins only when it is indented differently, and otherwise the
// first line stands alone as a one-line paragraph.
func (f *filler) takeSecond(ws, head string) error {
	if f.opts.prefixSet && f.opts.prefix != "" && ws != f.key {
		if err := f.flush(); err != nil {
			return err
		}
		f.start(ws, head)
		return nil
	}
	if !f.opts.crown && head == f.head {
		if err := f.flush(); err != nil {
			return err
		}
		f.start(ws, head)
		return nil
	}
	f.other = runeLen(head)
	f.body = padHead(f.base, f.other)
	f.state = 2
	return nil
}

// addWords adds the words of a line, whose head ends at column headCol, to
// the paragraph. Like fmt.c, which holds a paragraph in buffers of
// maxWords words and maxChars bytes, part of a paragraph that fills them
// is written right away.
func (f *filler) addWords(body string, headCol int) error {
	i := 0
	for i < len(body) {
		for i < len(body) && body[i] == ' ' {
			i++
		}
		start := i
		for i < len(body) && body[i] != ' ' {
			i++
		}
		if start == i {
			break
		}
		end := i
		for end < len(body) && body[end] == ' ' {
			end++
		}
		text, err := f.makeRoom(body[start:i], headCol+runeLen(body[:start]))
		if err != nil {
			return err
		}
		eol := end == len(body)
		w := word{
			text:   text,
			chars:  utf8.RuneCountInString(text),
			space:  end - i,
			period: endsPeriod(text),
			punct:  endsPunct(text),
			paren:  startsParen(text),
		}
		w.final = w.period && (eol || w.space > 1)
		if eol || f.opts.uniform {
			w.space = 1
			if w.final {
				w.space = 2
			}
		}
		if err := f.addWord(w, headCol+runeLen(body[:end])); err != nil {
			return err
		}
		i = end
	}
	return nil
}

// makeRoom makes room in the buffers for text, read up to the input column
// col, returning what is left of it to add. fmt.c fills the buffer up with
// the start of a word that doesn't fit first, writing that start out as it
// is when it's the only word.
func (f *filler) makeRoom(text string, col int) (string, error) {
	for len(text) > maxChars-f.wordBytes {
		if len(f.words) == 0 {
			if _, err := f.out.WriteString(text[:maxChars]); err != nil {
				return "", err
			}
			text = text[maxChars:]
			continue
		}
		if err := f.capFlush(len(f.words), col); err != nil {
			return "", err
		}
	}
	return text, nil
}

// addWord adds w, read up to the input column col, flushing the start of
// the paragraph when the word buffer is full.
func (f *filler) addWord(w word, col int) error {
	f.words = append(f.words, w)
	f.wordBytes += len(w.text)
	if len(f.words) == maxWords-1 {
		return f.capFlush(len(f.words)-1, col)
	}
	return nil
}

// flush fills and writes the pending paragraph. A tagged paragraph that
// never found a body line settles its secondary indent here.
func (f *filler) flush() error {
	if !f.active {
		return nil
	}
	// A tagged paragraph that found no body line keeps the secondary
	// indent of the previous paragraphs, or picks the default one when
	// that would not distinguish the two heads, as set_other_indent in
	// GNU fmt.c.
	if f.opts.tagged && !f.opts.crown && !f.opts.splitOnly && f.state == 1 {
		f.settleOther(runeLen(f.head))
		f.body = padHead(f.base, f.other)
	}
	f.active = false
	f.state = 0
	words := f.words
	defer func() {
		clear(words)
		f.words = words[:0]
		f.wordBytes = 0
	}()
	if len(words) == 0 {
		return f.emitLine(append(append(f.buf[:0], f.head...), '\n'))
	}
	// The end of a paragraph is a sentence break, as the manual defines
	// it, so the last word of every paragraph ends a sentence.
	last := &words[len(words)-1]
	last.period = true
	last.final = true
	first, other := runeLen(f.head), runeLen(f.body)
	best, err := f.optimize(words, first, other, f.seam)
	if err != nil {
		return err
	}
	_, err = f.putLines(words, best, len(words), first, other)
	return err
}

// putLines writes the lines of words chosen in best up to the word upTo,
// the first indented to first and the others to other, and returns the
// length of the last one.
func (f *filler) putLines(words []word, best []best, upTo, first, other int) (int, error) {
	last := 0
	for from := 0; from < upTo; {
		if err := f.ctx.Err(); err != nil {
			return 0, err
		}
		to := best[from].next
		indent := other
		if from == 0 {
			indent = first
		}
		var err error
		if last, err = f.putLine(words, from, to, indent); err != nil {
			return 0, err
		}
		from = to
	}
	return last, nil
}

// putLine writes the words between two breaks, behind the prefix and the
// indent column, and returns the length of the line.
func (f *filler) putLine(words []word, from, to, indent int) (int, error) {
	col := 0
	b := f.putSpaces(f.buf[:0], &col, f.prefixIndent)
	if f.opts.prefixSet {
		b = append(b, f.opts.prefix...)
		col += runeLen(f.opts.prefix)
	}
	b = f.putSpaces(b, &col, indent-col)
	for i := from; i < to; i++ {
		b = append(b, words[i].text...)
		col += words[i].chars
		if i+1 < to {
			b = f.putSpaces(b, &col, words[i].space)
		}
	}
	return col, f.emitLine(append(b, '\n'))
}

// putSpaces appends the spaces advancing the column by n to b, crossing tab
// stops with tabs once the input had any.
func (f *filler) putSpaces(b []byte, col *int, n int) []byte {
	target := *col + n
	if f.tabs {
		if stop := target / tabStops * tabStops; *col+1 < stop {
			for *col < stop {
				b = append(b, '\t')
				*col = (*col/tabStops + 1) * tabStops
			}
		}
	}
	for *col < target {
		b = append(b, ' ')
		*col++
	}
	return b
}

// emitLine writes b, keeping it as the buffer of the next line.
func (f *filler) emitLine(b []byte) error {
	f.buf = b
	_, err := f.out.Write(b)
	return err
}

func expandTabs(s string) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := tabStops - col%tabStops
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col++
	}
	return b.String()
}

func leadingBlanks(s string) (string, string) {
	n := countBlanks(s)
	return s[:n], s[n:]
}

func countBlanks(s string) int {
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return i
}

// endsPeriod follows check_punctuation in fmt.c: the word ends in one of
// ".?!", ignoring a run of closing parentheses or quotes after it.
func endsPeriod(text string) bool {
	if text == "" {
		return false
	}
	i := len(text) - 1
	for i > 0 && strings.IndexByte(closeSet, text[i]) >= 0 {
		i--
	}
	return strings.IndexByte(".?!", text[i]) >= 0
}

func endsPunct(text string) bool {
	return text != "" && strings.IndexByte(punctSet, text[len(text)-1]) >= 0
}

func startsParen(text string) bool {
	return text != "" && strings.IndexByte(openSet, text[0]) >= 0
}

func padHead(base string, col int) string {
	n := runeLen(base)
	if n >= col {
		return base
	}
	return base + strings.Repeat(" ", col-n)
}

// runeLen counts the width a string takes: one for each character, and one
// for each byte of an invalid UTF-8 encoding.
func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

const (
	defaultWidth = 75
	maxWidth     = 2500
	tabStops     = 8
	leeway       = 7
	defIndent    = 3
	maxWords     = 1000 // MAXWORDS
	maxChars     = 5000 // MAXCHARS
)

const (
	openSet  = "(['`\""
	closeSet = ")]'\""
)

// punctSet is the C locale punctuation of ispunct.
const punctSet = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

var _ coreutils.Program = (*Prog)(nil)
