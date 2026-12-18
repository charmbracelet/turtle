package grep

import (
	"bytes"
	"math"
	"strconv"
	"strings"
)

// filePrinter writes the output lines of one input: the prefixes, the
// context lines and the colors the options ask for.
type filePrinter struct {
	p     *Prog
	m     *matcher
	opts  options
	eol   string // how an output line ends
	multi bool   // whether the name of the input prefixes the lines
	label string
	col   *colors

	err      error        // the first write error
	wrote    bool         // whether any line was written
	runWrote *bool        // whether any line of any input was written
	printed  int64        // number of the last line written
	pending  []futureLine // the leading context candidates
	after    int64        // trailing context lines still to be written
	numWidth int          // the width the numbers are padded to, with -T
	buf      bytes.Buffer // the output line being built
}

// futureLine is a line held as leading context.
type futureLine struct {
	num  int64
	off  int64
	data []byte
}

// newFilePrinter returns the printer of one input.
func newFilePrinter(p *Prog, m *matcher, in searchInput, opts options, multiple bool, col *colors, runWrote *bool) *filePrinter {
	eol := "\n"
	if opts.nullData {
		eol = "\x00"
	}
	w := &filePrinter{p: p, m: m, opts: opts, eol: eol, multi: multiple, label: in.label(opts), col: col, runWrote: runWrote}
	if opts.initialTab {
		// The line numbers and the byte offsets are padded so the lines of
		// an input all start at the same column, like GNU grep does with
		// the size of the input.
		if size, ok := p.inputSize(in); ok {
			if opts.lineNum && size < math.MaxInt64 {
				// The line numbers start at one.
				size++
			}
			for size > 0 {
				w.numWidth++
				size /= 10
			}
		} else {
			// Match GNU grep's width for unknown input sizes: the 19 decimal
			// digits of a signed 64-bit integer (INTMAX_MAX / off_t max).
			w.numWidth = 19
		}
	}
	return w
}

// line writes one line of the input, as selected or as context, with the
// leading and trailing context the options ask for. The data of a line
// held as leading context must stay unchanged until the next selected one.
func (w *filePrinter) line(selected bool, num, off int64, data []byte) {
	if !w.opts.context() {
		if selected {
			w.write(selected, num, off, data)
		}
		return
	}
	if w.after > 0 {
		// Trailing context is being written: a selected line joins the
		// group and arms it again.
		w.pending = w.pending[:0]
		w.write(selected, num, off, data)
		if selected {
			w.after = w.opts.after
		} else {
			w.after--
		}
		return
	}
	if selected {
		for _, held := range w.pending {
			if held.num > w.printed {
				w.write(false, held.num, held.off, held.data)
			}
		}
		w.pending = w.pending[:0]
		w.write(true, num, off, data)
		w.after = w.opts.after
		return
	}
	if w.opts.before == 0 {
		// Holding a line only to drop it would allocate for every line.
		return
	}
	// A non-selected line: hold it as leading context.
	w.pending = append(w.pending, futureLine{num: num, off: off, data: data})
	if int64(len(w.pending)) > w.opts.before {
		w.pending = w.pending[1:]
	}
}

// trailing reports whether trailing context lines are still to be written.
func (w *filePrinter) trailing() bool {
	return w.opts.context() && w.after > 0
}

// leading returns how many of the last lines not selected may still be
// written, as the leading context of a selected line.
func (w *filePrinter) leading() int64 {
	if !w.opts.context() {
		return 0
	}
	return w.opts.before
}

// match writes one matched part of a line, as the -o option asks for.
func (w *filePrinter) match(selected bool, num, off int64, data []byte) {
	b := &w.buf
	b.Reset()
	w.prefix(b, selected, num, off, len(data))
	w.colored(b, w.col.matchColor(selected), data)
	b.WriteString(w.eol)
	w.print(b.Bytes())
}

// binaryMatches writes that a binary input matches, in place of its lines.
// Like a line, it separates the groups of the inputs after it, as GNU grep
// does, but it's no group itself, so no separator comes before it.
func (w *filePrinter) binaryMatches() {
	*w.runWrote = true
	w.print([]byte("Binary file " + w.label + " matches\n"))
}

// write writes one output line, with the separator between groups of
// non-adjacent lines the context options ask for. Lines of different
// inputs are never adjacent.
func (w *filePrinter) write(selected bool, num, off int64, data []byte) {
	adjacent := w.wrote && num == w.printed+1
	if *w.runWrote && !adjacent {
		w.separator()
	}
	w.wrote = true
	*w.runWrote = true
	w.printed = num
	matches := w.matches(selected, data)
	if w.opts.onlyMatching {
		for _, loc := range matches {
			if loc[0] == loc[1] {
				// GNU grep writes no empty match, though its line still
				// joins a group.
				continue
			}
			w.match(selected, num, off+int64(loc[0]), data[loc[0]:loc[1]])
		}
		return
	}
	b := &w.buf
	b.Reset()
	w.prefix(b, selected, num, off, len(data))
	w.content(b, selected, data, matches)
	b.WriteString(w.eol)
	w.print(b.Bytes())
}

// matches returns where the patterns match a line being written, when its
// matches are colored or written alone with -o. Only the lines that match
// the patterns have any: the selected ones, or the context ones with -v.
// They're found only once a line is written, since most lines never are.
func (w *filePrinter) matches(selected bool, data []byte) [][]int {
	if w.col == nil && !w.opts.onlyMatching {
		return nil
	}
	if selected == w.opts.invert {
		return nil
	}
	return w.m.find(data)
}

// prefix writes the fields that prefix an output line: the file name, the
// line number and the byte offset, always in that order, and the tab that
// -T puts before the content.
func (w *filePrinter) prefix(b *bytes.Buffer, selected bool, num, off int64, len int) {
	sep := byte(':')
	if !selected {
		sep = '-'
	}
	fields := 0
	if w.multi {
		sepCh := sep
		if w.opts.nullName {
			sepCh = 0
		}
		w.field(b, w.label, 'f', sepCh)
		fields++
	}
	if w.opts.lineNum {
		w.numField(b, num, 'l', sep)
		fields++
	}
	if w.opts.byteOffset {
		w.numField(b, off, 'b', sep)
		fields++
	}
	if w.opts.initialTab && fields > 0 && len > 0 {
		b.WriteByte('\t')
	}
}

// numString returns a line number or byte offset, padded to the width the
// lines of an input are aligned on.
func (w *filePrinter) numString(n int64) string {
	s := strconv.FormatInt(n, 10)
	if pad := w.numWidth - len(s); pad > 0 {
		s = strings.Repeat(" ", pad) + s
	}
	return s
}

// numField writes one prefix field of a line number or byte offset.
func (w *filePrinter) numField(b *bytes.Buffer, n int64, which, sep byte) {
	if w.col != nil {
		w.field(b, w.numString(n), which, sep)
		return
	}
	var digits [20]byte
	num := strconv.AppendInt(digits[:0], n, 10)
	for range w.numWidth - len(num) {
		b.WriteByte(' ')
	}
	b.Write(num)
	b.WriteByte(sep)
}

// field writes one prefix field, with the separator that follows it.
func (w *filePrinter) field(b *bytes.Buffer, text string, which, sep byte) {
	b.WriteString(w.col.colorize(w.col.fieldColor(which), text))
	b.WriteString(w.col.sepColor(string(sep)))
}

// content writes the content of an output line, surrounding the parts
// between the matches with the line colors and the matches with the match
// ones.
func (w *filePrinter) content(b *bytes.Buffer, selected bool, data []byte, matches [][]int) {
	lc := w.col.lineColor(selected)
	mc := w.col.matchColor(selected)
	pos := 0
	for _, loc := range matches {
		if loc[0] < pos {
			continue
		}
		if loc[0] > pos {
			w.colored(b, lc, data[pos:loc[0]])
		}
		w.colored(b, mc, data[loc[0]:loc[1]])
		pos = loc[1]
	}
	if pos < len(data) {
		w.colored(b, lc, data[pos:])
	}
}

// colored writes text colored with seq, copying it as it is when there's
// no color to surround it with.
func (w *filePrinter) colored(b *bytes.Buffer, seq string, text []byte) {
	if w.col == nil || seq == "" {
		b.Write(text)
		return
	}
	b.WriteString(w.col.colorize(seq, string(text)))
}

// separator writes the line that separates two groups of context lines.
func (w *filePrinter) separator() {
	if w.opts.groupSepNo || !w.opts.context() {
		return
	}
	w.print([]byte(w.col.sepColor(w.opts.groupSep) + w.eol))
}

// print writes one output line, holding the first write error.
func (w *filePrinter) print(line []byte) {
	if w.err != nil {
		return
	}
	if _, err := w.p.out.Write(line); err != nil {
		w.err = err
	}
}

// printName writes the name of an input, as the -l and -L options ask for.
// Like the counts, it ignores the write errors.
func (p *Prog) printName(name string, opts options, col *colors) {
	eol := "\n"
	if opts.nullName {
		eol = "\x00"
	}
	p.printSummary(col.colorize(col.fieldColor('f'), name) + eol)
}

// printSummary writes the line summing up an input, ignoring the write
// errors.
func (p *Prog) printSummary(line string) {
	_, _ = p.out.WriteString(line)
}
