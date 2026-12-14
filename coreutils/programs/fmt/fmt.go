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
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/numparse"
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
// ending.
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

	ok := true
	for _, in := range input.List(operands) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !in.Stdin && in.Name == "" {
			stdopts.Errorf(p.Runtime, "fmt", "invalid zero-length file name")
			ok = false
			continue
		}
		if err := p.fillFile(ctx, in, opts); err != nil {
			var writeErr *writeError
			switch {
			case errors.As(err, &writeErr):
				stdopts.Errorf(p.Runtime, "fmt", "write error: %v", writeErr.err)
				return &coreutils.ExitError{Code: 1, Err: writeErr.err}
			case ctx.Err() != nil:
				return ctx.Err()
			default:
				stdopts.Errorf(p.Runtime, "fmt", "%s: %v", in.Label(), patherr.Unwrap(err))
				ok = false
			}
		}
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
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
	ctx context.Context, in input.Input, opts options,
) error {
	r, err := input.Open(p.Runtime, ctx, in)
	if err != nil {
		return err
	}

	f := &filler{ctx: ctx, opts: opts, out: p.Stdout}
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
	out          io.Writer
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
			var b strings.Builder
			col := 0
			f.putSpaces(&b, &col, f.opts.prefixLead)
			b.WriteByte('\n')
			return f.emit(b.String())
		case f.opts.prefixSet && !terminated:
			return nil
		default:
			return f.emit("\n")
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
			return f.emit(head + "\n")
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
		f.addWords(rest)
		return nil
	}
	f.start(ws, head)
	f.addWords(rest)
	return nil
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
	var b strings.Builder
	col := 0
	f.putSpaces(&b, &col, next)
	b.WriteString(o.prefix[:matched])
	col += matched
	if !blankTail {
		f.putSpaces(&b, &col, wsCol+matched-col)
		b.WriteString(rec[wsBytes+matched:])
	}
	if nl {
		b.WriteByte('\n')
	}
	return f.emit(b.String())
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

func (f *filler) addWords(body string) {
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
		eol := end == len(body)
		w := word{
			text:   body[start:i],
			chars:  utf8.RuneCountInString(body[start:i]),
			space:  end - i,
			period: endsPeriod(body[start:i]),
			punct:  endsPunct(body[start:i]),
			paren:  startsParen(body[start:i]),
		}
		w.final = w.period && (eol || w.space > 1)
		if eol || f.opts.uniform {
			w.space = 1
			if w.final {
				w.space = 2
			}
		}
		f.words = append(f.words, w)
		i = end
	}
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
		if f.other == runeLen(f.head) {
			f.other = 0
			if f.head == "" {
				f.other = defIndent
			}
		}
		f.body = padHead(f.base, f.other)
	}
	f.active = false
	f.state = 0
	words := f.words
	f.words = nil
	if len(words) == 0 {
		return f.emit(f.head + "\n")
	}
	// The end of a paragraph is a sentence break, as the manual defines
	// it, so the last word of every paragraph ends a sentence.
	last := &words[len(words)-1]
	last.period = true
	last.final = true
	best, err := f.optimize(words)
	if err != nil {
		return err
	}
	from := 0
	for from < len(words) {
		if err := f.ctx.Err(); err != nil {
			return err
		}
		to := best[from].next
		indent := runeLen(f.body)
		if from == 0 {
			indent = runeLen(f.head)
		}
		if err := f.putLine(words, from, to, indent); err != nil {
			return err
		}
		from = to
	}
	return nil
}

// best is the cheapest break after a word, with the length and the cost of
// the line it opens.
type best struct {
	next   int
	length int
	cost   cost
}

// optimize settles the break after every word, from the last one backwards
// so each choice sees the settled cost of the words it leaves over.
func (f *filler) optimize(words []word) ([]best, error) {
	n := len(words)
	done := make([]best, n+1)
	done[n] = best{next: n, length: f.opts.width}
	for i := n - 1; i >= 0; i-- {
		if err := f.ctx.Err(); err != nil {
			return nil, err
		}
		line := runeLen(f.head)
		if i > 0 {
			line = runeLen(f.body)
		}
		line += words[i].chars
		var chosen best
		for j := i + 1; ; j++ {
			c := f.lineCost(done, j, line) + done[j].cost
			if chosen.next == 0 || c < chosen.cost {
				chosen = best{next: j, length: line, cost: c}
			}
			if j == n {
				break
			}
			line += words[j-1].space + words[j].chars
			if line > f.opts.width {
				break
			}
		}
		chosen.cost += f.baseCost(words, i)
		done[i] = chosen
	}
	return done, nil
}

// cost weighs a break as fmt.c does: the equivalent departure from the
// goal length, times ten.
type cost int64

func equiv(n int) cost {
	return cost(n * n)
}

func shortCost(n int) cost {
	return equiv(10 * n)
}

func raggedCost(n int) cost {
	return shortCost(n) / 2
}

func (f *filler) lineCost(done []best, j, line int) cost {
	if j == len(done)-1 {
		return 0
	}
	c := shortCost(f.opts.goal - line)
	if done[j].next != len(done)-1 {
		c += raggedCost(line - done[j].length)
	}
	return c
}

// baseCost is the constant component of breaking before a word: a bonus at
// the end of a sentence, and the penalties for a break that orphans a
// sentence's first or last word, all as the manual's sentence rules ask.
func (f *filler) baseCost(words []word, i int) cost {
	c := lineBase
	if i > 0 {
		prev := &words[i-1]
		switch {
		case prev.period:
			if prev.final {
				c -= sentenceBonus
			} else {
				c += noBreakCost
			}
		case prev.punct:
			c -= punctBonus
		case i > 1 && words[i-2].final:
			c += widowCost(prev.chars)
		}
	}
	if words[i].paren {
		c -= parenBonus
	} else if words[i].final {
		c += orphanCost(words[i].chars)
	}
	return c
}

func widowCost(n int) cost {
	return cost(widowBase / (n + 2))
}

func orphanCost(n int) cost {
	return cost(orphanBase / (n + 2))
}

// putLine writes the words between two breaks, behind the prefix and the
// indent column.
func (f *filler) putLine(words []word, from, to, indent int) error {
	var b strings.Builder
	b.Grow(to - from + indent + 8)
	col := 0
	f.putSpaces(&b, &col, f.prefixIndent)
	if f.opts.prefixSet {
		b.WriteString(f.opts.prefix)
		col += runeLen(f.opts.prefix)
	}
	f.putSpaces(&b, &col, indent-col)
	for i := from; i < to; i++ {
		b.WriteString(words[i].text)
		col += words[i].chars
		if i+1 < to {
			f.putSpaces(&b, &col, words[i].space)
		}
	}
	b.WriteByte('\n')
	return f.emit(b.String())
}

// putSpaces advances the column by n, crossing tab stops with tabs once
// the input had any.
func (f *filler) putSpaces(b *strings.Builder, col *int, n int) {
	target := *col + n
	if f.tabs {
		if stop := target / tabStops * tabStops; *col+1 < stop {
			for *col < stop {
				b.WriteByte('\t')
				*col = (*col/tabStops + 1) * tabStops
			}
		}
	}
	for *col < target {
		b.WriteByte(' ')
		*col++
	}
}

func (f *filler) emit(s string) error {
	if _, err := io.WriteString(f.out, s); err != nil {
		return &writeError{err: err}
	}
	return nil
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

// options holds the parsed command line options.
type options struct {
	width      int
	goal       int
	crown      bool
	tagged     bool
	splitOnly  bool
	uniform    bool
	prefix     string
	prefixLead int
	prefixFull int
	prefixSet  bool
	goalRaw    string
	widthSet   bool
	goalSet    bool
}

// setPrefix follows set_prefix in fmt.c: the argument's spaces are
// trimmed, the stripped lead becoming required before the prefix and the
// stripped tail becoming required whitespace after it.
func (o *options) setPrefix(raw string) {
	o.prefixSet = true
	o.prefixLead = len(raw) - len(strings.TrimLeft(raw, " "))
	p := raw[o.prefixLead:]
	o.prefixFull = len(p)
	o.prefix = strings.TrimRight(p, " ")
}

// matchPrefix reports whether a line carries the prefix and is thus
// subject to formatting, returning the count of characters consumed from
// it for a failed copy_rest. The set_prefix lead is required even when the
// trimmed prefix comes out empty.
func (o options) matchPrefix(ws, rest string) (int, bool) {
	if len(ws) < o.prefixLead {
		return 0, false
	}
	if o.prefix == "" {
		return 0, true
	}
	matched := commonPrefix(rest, o.prefix)
	if matched < len(o.prefix) {
		return matched, false
	}
	return matched, countBlanks(rest[matched:]) >= o.prefixFull-len(o.prefix)
}

// status1Error wraps the GNU numeric diagnostic, which fmt reports with
// status 1 and without the try-help hint.
type status1Error struct {
	err error
}

func (e status1Error) Error() string { return e.err.Error() }

func (e status1Error) Unwrap() error { return e.err }

// hint1Error wraps a usage diagnostic that fmt.c also exits 1 with, after
// closing it with the try-help hint.
type hint1Error struct {
	err error
}

func (e hint1Error) Error() string { return e.err.Error() }

func (e hint1Error) Unwrap() error { return e.err }

// setup derives the goal and the width left out, as fmt.c does: the width
// defaults to 75, the goal to LEEWAY percent less, and a goal given alone
// widens the width to it plus 10. A goal is bound to the width in effect
// before that widening, exactly as the range given to xdectoumax is.
func (o *options) setup() error {
	if o.goalSet {
		if o.goal > o.width {
			return status1Error{fmt.Errorf("invalid goal: %s", quote(o.goalRaw))}
		}
		if !o.widthSet {
			o.width = o.goal + 10
		}
		return nil
	}
	o.goal = o.width * (2*(100-leeway) + 1) / 200
	return nil
}

var longOptions = map[string]rune{
	"crown-margin":     'c',
	"tagged-paragraph": 't',
	"width":            'w',
	"goal":             'g',
	"prefix":           'p',
	"split-only":       's',
	"uniform-spacing":  'u',
}

var optSet = getopt.Set{Valued: "wgp", Long: longOptions}

const usage = `Usage: fmt [-WIDTH] [OPTION]... [FILE]...
Reformat each paragraph in the FILE(s), writing to standard output.
The option -WIDTH is an abbreviated form of --width=DIGITS.
With no FILE, or when FILE is -, read standard input.

  -c
  --crown-margin
         preserve the indentation of the first two lines within a
         paragraph, and align the left margin of each later line with
         that of the second
  -g
  --goal=GOAL
         try to make lines GOAL characters wide, 7% shorter than the
         width by default
  -p
  --prefix=PREFIX
         reformat only lines beginning with PREFIX, reattaching the
         prefix to reformatted lines, and pass the others through
  -s
  --split-only
         split long lines, but do not refill
  -t
  --tagged-paragraph
         like crown margin, except that a first line indented like the
         second stands as a one-line paragraph
  -u
  --uniform-spacing
         one space between words, two after sentences
  -w
  --width=WIDTH
         maximum line width, 75 characters by default, or GOAL plus 10
         when only -g is given
` + stdopts.Tail

// legacyWidth splits the old plain form of the width, a dash followed by a
// digit, as fmt.c recognizes it in the first argument alone. The rest is
// validated as a width, so a mixed value like -72x errors like GNU's.
func legacyWidth(s string) (string, bool) {
	if len(s) > 1 && s[0] == '-' && numparse.IsDigit(s[1]) {
		return s[1:], true
	}
	return "", false
}

func parseFlags(args []string) (options, []string, error) {
	opts := options{width: defaultWidth}
	if len(args) > 0 {
		if digits, ok := legacyWidth(args[0]); ok {
			n, err := parseDim("width", digits)
			if err != nil {
				return opts, nil, err
			}
			opts.width, opts.widthSet = n, true
			args = args[1:]
		}
	}
	operands, err := optSet.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'c':
			opts.crown = true
		case 'g':
			n, err := parseDim("goal", value)
			if err != nil {
				return err
			}
			opts.goal, opts.goalSet, opts.goalRaw = n, true, value
		case 'p':
			opts.setPrefix(value)
		case 's':
			opts.splitOnly = true
		case 't':
			opts.tagged = true
		case 'u':
			opts.uniform = true
		case 'w':
			n, err := parseDim("width", value)
			if err != nil {
				return err
			}
			opts.width, opts.widthSet = n, true
		default:
			if opt >= '0' && opt <= '9' {
				return hint1Error{fmt.Errorf("invalid option -- %c; -WIDTH is recognized"+
					" only when it is the first\noption; use -w N instead", opt)}
			}
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return opts, operands, err
	}
	err = opts.setup()
	return opts, operands, err
}

func parseDim(name, s string) (int, error) {
	n, err := numparse.Unsigned(s)
	if err != nil || n > maxWidth {
		return 0, status1Error{fmt.Errorf("invalid %s: %s", name, quote(s))}
	}
	return int(n), nil
}

// quote shows a value the way gnulib's quote does: as it stands when it is
// a safe shell word, single quoted otherwise.
func quote(s string) string {
	if s == "" {
		return "''"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case strings.IndexByte("@%+=:,./-_", c) >= 0:
		default:
			return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
		}
	}
	return s
}

// writeError marks an error as coming from writing to the standard output.
type writeError struct {
	err error
}

func (e *writeError) Error() string {
	return e.err.Error()
}

func (e *writeError) Unwrap() error {
	return e.err
}

const (
	defaultWidth = 75
	maxWidth     = 2500
	tabStops     = 8
	leeway       = 7
	defIndent    = 3
)

// The cost table of fmt.c, in its units of a tenth of a column deviation.
const (
	lineBase      = cost(4900)   // EQUIV (70)
	widowBase     = 40000        // EQUIV (200), scaled by the word length
	orphanBase    = 22500        // EQUIV (150), scaled by the word length
	sentenceBonus = cost(2500)   // EQUIV (50)
	noBreakCost   = cost(360000) // EQUIV (600)
	parenBonus    = cost(1600)   // EQUIV (40)
	punctBonus    = cost(1600)   // EQUIV (40)
	openSet       = "(['`\""
	closeSet      = ")]'\""
)

// punctSet is the C locale punctuation of ispunct.
const punctSet = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

var _ coreutils.Program = (*Prog)(nil)
