package grep

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strconv"

	"charm.land/turtle/coreutils/internal/ctxio"
	"charm.land/turtle/coreutils/internal/textutil"
)

// searchInput is one input of a search: the standard input, a file operand,
// or a file met while recursing.
type searchInput struct {
	name   string // the name as given
	stdin  bool
	fsName string // the name the file system is asked for
}

// label returns the name of the input as the output writes it.
func (in searchInput) label(opts options) string {
	if in.stdin {
		if opts.label != "" {
			return opts.label
		}
		return "(standard input)"
	}
	return in.name
}

// accessError is an error opening or reading an input file, the messages of
// which -s suppresses.
type accessError struct {
	err error
}

func (e *accessError) Error() string { return e.err.Error() }
func (e *accessError) Unwrap() error { return e.err }

// searchFile searches one input for matching lines, writing the output the
// options ask for, and reports whether any line was selected. wrote tells
// whether an input already wrote a line, and is set once this one does.
func (p *Prog) searchFile(ctx context.Context, m *matcher, in searchInput, opts options, multiple bool, col *colors, wrote *bool) (matched bool, err error) {
	r, err := p.openInput(ctx, in)
	if err != nil {
		return false, &accessError{err}
	}
	defer func() {
		if cerr := r.Close(); cerr != nil && err == nil {
			err = &accessError{cerr}
		}
	}()
	s := &searcher{
		p: p, m: m, in: in, opts: opts, col: col,
		w: newFilePrinter(p, m, in, opts, multiple, col, wrote),
	}
	if opts.maxCount == 0 {
		// No line is ever selected, but the output is still finalized.
		s.done = true
	}
	var scanErr error
	if m.pre != nil && !p.lineByLine {
		scanErr = s.scanChunks(ctx, r)
	} else {
		scanErr = s.scanLines(ctx, r)
	}
	if scanErr != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return s.selected, &accessError{scanErr}
	}
	s.finish()
	if s.w.err != nil {
		return s.selected, s.w.err
	}
	return s.selected, nil
}

// scanLines searches the input one line at a time, running the patterns on
// every line. It returns the error which ended the reading, besides the end
// of the input.
func (s *searcher) scanLines(ctx context.Context, r io.Reader) error {
	reader := bufio.NewReader(r)
	term := textutil.Delim(s.opts.nullData)
	var offset int64
	for !s.done {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, readErr := reader.ReadBytes(term)
		if len(line) > 0 {
			data := line
			if data[len(data)-1] == term {
				data = data[:len(data)-1]
				data = textutil.TrimEOLCR(data, term)
			}
			s.lineNum++
			s.line(data, s.lineNum, offset)
			offset += int64(len(line))
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
	return nil
}

// inputSize returns the size of a regular input, which -T aligns its
// numbers on. Non-regular streams such as pipes report none.
func (p *Prog) inputSize(in searchInput) (int64, bool) {
	if in.stdin {
		f, ok := p.Stdin.(interface{ Stat() (fs.FileInfo, error) })
		if !ok {
			return 0, false
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			return 0, false
		}
		return fi.Size(), true
	}
	if p.FS == nil {
		return 0, false
	}
	fi, err := fs.Stat(p.FS, in.fsName)
	if err != nil || !fi.Mode().IsRegular() {
		return 0, false
	}
	return fi.Size(), true
}

// openInput returns a reader for one input. Reads stop early when ctx is
// done. The standard input isn't owned by the caller, so it's wrapped on a
// no-op closer.
func (p *Prog) openInput(ctx context.Context, in searchInput) (io.ReadCloser, error) {
	if in.stdin {
		if p.Stdin == nil {
			return nil, errors.New("no standard input available")
		}
		return io.NopCloser(ctxio.NewReader(ctx, p.Stdin)), nil
	}
	if p.FS == nil {
		return nil, errors.New("no file system available")
	}
	f, err := p.FS.Open(in.fsName)
	if err != nil {
		return nil, err
	}
	return ctxio.ReadCloser{Ctx: ctx, RC: f}, nil
}

// searcher holds the state of the search of one input.
type searcher struct {
	p    *Prog
	m    *matcher
	in   searchInput
	opts options
	w    *filePrinter
	col  *colors

	selected bool
	count    int64 // selected lines so far
	lineNum  int64 // lines read so far
	binary   bool  // the input holds null bytes
	done     bool  // the rest of the input is left unread
	maxed    bool  // the max count of selected lines was reached
}

// line processes one line of the input.
func (s *searcher) line(data []byte, num, off int64) {
	if s.maxed {
		// Only the trailing context of the last selected line is written.
		// The input is left as soon as it is, since the next line may be
		// slow to come from a pipe.
		s.w.line(false, num, off, data)
		if !s.w.trailing() || s.w.err != nil {
			s.done = true
		}
		return
	}
	if s.makesBinary(data) {
		s.binary = true
	}
	if s.binary {
		s.binaryLine(data)
		return
	}
	selected := s.m.matches(data)
	if selected {
		s.selected = true
		s.count++
	}
	switch s.opts.output {
	case 'q':
		if selected {
			s.done = true
		}
	case 'c':
		// The count is written at the end of the input.
	case 'l', 'L':
		if selected {
			if s.opts.output == 'l' {
				s.p.printName(s.in.label(s.opts), s.opts, s.col)
			}
			s.done = true
		}
	default:
		s.w.line(selected, num, off, data)
		if s.w.err != nil {
			s.done = true
			return
		}
	}
	if s.opts.maxCount >= 0 && s.count >= s.opts.maxCount {
		// Stop after the selected lines the max count asks for, but write
		// the trailing context that follows them.
		s.maxed = true
		if !s.w.trailing() {
			s.done = true
		}
	}
}

// makesBinary reports whether some lines make a text input binary: they
// hold a null byte, which neither -z nor -a takes for text.
func (s *searcher) makesBinary(lines []byte) bool {
	return !s.opts.nullData && s.opts.binary != 'a' && !s.binary && bytes.IndexByte(lines, 0) >= 0
}

// binaryLine processes one line of an input which null bytes made binary.
func (s *searcher) binaryLine(data []byte) {
	if s.opts.binary == 'I' {
		// Any unprocessed input is taken not to match.
		s.done = true
		return
	}
	// The default keeps finding the selected lines of the rest of the
	// input, but suppresses their output, reporting the input as binary and
	// leaving it unread as soon as one is selected.
	if !s.m.matches(data) {
		return
	}
	s.selected = true
	s.count++
	if s.opts.maxCount >= 0 && s.count >= s.opts.maxCount {
		// The count stands as the max count asks for, and the rest of
		// the input is left unread.
		s.done = true
	}
	switch s.opts.output {
	case 'c':
		// The count keeps running through the rest of the input, unless
		// the max count above left it unread.
	case 'q':
		s.done = true
	case 'l':
		s.p.printName(s.in.label(s.opts), s.opts, s.col)
		s.done = true
	case 'L':
		s.done = true
	default:
		s.w.binaryMatches()
		s.done = true
	}
}

// finish writes what the output options ask for at the end of an input.
func (s *searcher) finish() {
	switch s.opts.output {
	case 'c':
		sep := ":"
		if s.opts.nullName {
			sep = "\x00"
		}
		prefix := ""
		if s.w.multi {
			prefix = s.col.colorize(s.col.fieldColor('f'), s.in.label(s.opts)) + sep
		}
		s.p.printSummary(prefix + strconv.FormatInt(s.count, 10) + "\n")
	case 'L':
		if !s.selected {
			s.p.printName(s.in.label(s.opts), s.opts, s.col)
		}
	}
}
