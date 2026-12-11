package grep

import (
	"bytes"
	"context"
	"errors"
	"io"

	"charm.land/turtle/coreutils/internal/textutil"
)

// chunkSize is the size of the buffer the prefiltered searches read into,
// which only grows to hold a longer line.
const chunkSize = 64 << 10

// maxEmptyReads is how many reads in a row may return nothing before the
// input is taken to be broken, as bufio does.
const maxEmptyReads = 100

// chunks holds the input of a prefiltered search, read into a buffer a
// chunk at a time.
type chunks struct {
	r    io.Reader
	term byte // the line terminator

	buf  []byte
	low  []byte // buf with its ASCII letters lowered, for the folded needles
	base int64  // the input offset of buf[0]
	pos  int    // the start of the bytes not searched yet
	n    int    // the end of the bytes read

	// kept tells whether the bytes searched must stay unchanged, since the
	// printer may hold lines of them as leading context.
	kept bool
	fold bool // whether low is needed
}

// fill reads more of the input after the bytes not searched yet, and
// returns the end of the complete lines they hold then. With an error, the
// bytes after them are the last line of the input, without its terminator.
func (c *chunks) fill() (int, error) {
	c.makeRoom()
	for range maxEmptyReads {
		from := c.n
		read, err := c.r.Read(c.buf[c.n:])
		c.n += read
		end := c.pos
		// The bytes read before hold no terminator, or they would have
		// been searched.
		if i := bytes.LastIndexByte(c.buf[from:c.n], c.term); i >= 0 {
			end = from + i + 1
		}
		if read > 0 || err != nil {
			return end, err
		}
	}
	return c.pos, io.ErrNoProgress
}

// makeRoom moves the bytes not searched yet to the front of a full buffer,
// or into a buffer twice as large when they fill it. A buffer the printer
// holds lines of is never written again.
func (c *chunks) makeRoom() {
	if c.n < len(c.buf) {
		return
	}
	buf := c.buf
	if c.pos == 0 {
		buf = make([]byte, 2*len(c.buf))
	} else if c.kept {
		buf = make([]byte, len(c.buf))
	}
	copy(buf, c.buf[c.pos:c.n])
	c.base += int64(c.pos)
	c.n -= c.pos
	c.pos = 0
	c.buf = buf
}

// scanChunks searches the input a chunk at a time, running the patterns
// only on the lines which hold every needle of the prefilter. The other
// lines are skipped as a whole, but for the context lines the output shows.
// It returns the error which ended the reading, besides the end of the
// input. Like scanLines, it checks ctx before each line and each read.
func (s *searcher) scanChunks(ctx context.Context, r io.Reader) error {
	if len(s.p.buf) == 0 {
		s.p.buf = make([]byte, chunkSize)
	}
	c := &chunks{
		r: r, term: textutil.Delim(s.opts.nullData),
		buf: s.p.buf, low: s.p.low,
		kept: s.w.leading() > 0, fold: s.m.pre.fold,
	}
	defer func() {
		// A buffer grown for a long line isn't kept for the next input.
		if len(c.buf) <= chunkSize {
			s.p.buf, s.p.low = c.buf, c.low
		}
	}()
	next := make([]int, len(s.m.pre.needles))
	for !s.done {
		if err := ctx.Err(); err != nil {
			return err
		}
		end, readErr := c.fill()
		if err := s.scanWindow(ctx, c, end, next); err != nil {
			return err
		}
		if readErr == nil {
			continue
		}
		// Like scanLines, the error is only met reading the last line,
		// after the complete ones.
		if s.done {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.scanWindow(ctx, c, c.n, next); err != nil {
			return err
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		return readErr
	}
	return nil
}

// scanWindow searches the complete lines from the bytes not searched yet to
// end. next is where each needle occurs next, as the prefilter finds it.
func (s *searcher) scanWindow(ctx context.Context, c *chunks, end int, next []int) error {
	if c.fold {
		if len(c.low) < len(c.buf) {
			c.low = make([]byte, len(c.buf))
		}
		lower(c.low[c.pos:end], c.buf[c.pos:end])
	}
	for i := range next {
		next[i] = -1
	}
	from := c.pos
	for from < end && !s.done {
		start, found := s.m.pre.find(c.buf, c.low, from, end, c.term, next)
		if !found {
			start = end
		}
		if err := s.skip(ctx, c, from, start); err != nil {
			return err
		}
		if !found || s.done {
			break
		}
		var err error
		if from, err = s.emit(ctx, c, start, end); err != nil {
			return err
		}
	}
	c.pos = end
	return nil
}

// skip goes over the lines of buf[from:to], which miss a needle and so
// aren't selected. Only the lines the output shows as context go through
// line, the others are just counted.
func (s *searcher) skip(ctx context.Context, c *chunks, from, to int) error {
	var err error
	for from < to && !s.done && (s.maxed || s.w.trailing() && !s.binary) {
		if from, err = s.emit(ctx, c, from, to); err != nil {
			return err
		}
	}
	if from == to || s.done {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// The last lines may be the leading context of a line that follows.
	tail := to
	for range s.w.leading() {
		if tail == from {
			break
		}
		tail = from + bytes.LastIndexByte(c.buf[from:tail-1], c.term) + 1
	}
	// The last line of the input may miss its terminator, but no line
	// follows it to number.
	lines := c.buf[from:tail]
	s.lineNum += int64(bytes.Count(lines, []byte{c.term}))
	if s.makesBinary(lines) {
		s.binary = true
		if s.opts.binary == 'I' {
			s.done = true
			return nil
		}
	}
	for tail < to && !s.done {
		if tail, err = s.emit(ctx, c, tail, to); err != nil {
			return err
		}
	}
	return nil
}

// emit passes the line starting at buf[start] to line, unless ctx is done,
// and returns where the next one starts. The lines end at end, the last one
// maybe without its terminator.
func (s *searcher) emit(ctx context.Context, c *chunks, start, end int) (int, error) {
	if err := ctx.Err(); err != nil {
		return start, err
	}
	stop, next := end, end
	if i := bytes.IndexByte(c.buf[start:end], c.term); i >= 0 {
		stop, next = start+i, start+i+1
	}
	data := c.buf[start:stop]
	if next > stop {
		data = textutil.TrimEOLCR(data, c.term)
	}
	s.lineNum++
	s.line(data, s.lineNum, c.base+int64(start))
	return next, nil
}
