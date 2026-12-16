package sort

import (
	"bufio"
	"context"
	"errors"
	"io"

	"charm.land/turtle/coreutils/internal/input"
)

// canStream reports whether -m can merge the inputs while reading them:
// only when writing to the standard output, which can't clobber an input,
// and when the standard input isn't read more than once.
func canStream(opts options, inputs []input.Input) bool {
	if !opts.merge || opts.hasOutput {
		return false
	}
	stdin := 0
	for _, in := range inputs {
		if in.Stdin {
			stdin++
		}
	}
	return stdin <= 1
}

// mergeSource is an input being merged, holding its current line.
type mergeSource struct {
	in   input.Input
	br   *bufio.Reader
	buf  []byte
	line sortLine
	keys []keyRange
	ok   bool
}

func newMergeSource(in input.Input, r io.Reader, opts options) *mergeSource {
	return &mergeSource{
		in:   in,
		br:   bufio.NewReaderSize(r, 64*1024),
		keys: make([]keyRange, len(opts.keys)),
	}
}

// advance reads the next line of the source, setting ok when there's one.
func (s *mergeSource) advance(opts options) error {
	s.buf = s.buf[:0]
	for {
		chunk, err := s.br.ReadSlice(opts.delimiter())
		s.buf = append(s.buf, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			s.ok = false
			return err
		}
		if len(s.buf) == 0 {
			s.ok = false
			return nil
		}
		data := s.buf
		if err == nil {
			data = data[:len(data)-1]
		}
		s.line = opts.line(data, s.keys)
		s.ok = true
		return nil
	}
}

// mergeStream merges the presorted inputs to the standard output, reading
// them as it goes.
func (p *Prog) mergeStream(ctx context.Context, inputs []input.Input, opts options) error {
	srcs := make([]*mergeSource, 0, len(inputs))
	for _, in := range inputs {
		r, err := input.Open(p.Runtime, ctx, in)
		if err != nil {
			return p.readError(ctx, in, err)
		}
		defer r.Close()
		srcs = append(srcs, newMergeSource(in, r, opts))
	}
	return p.merge(ctx, srcs, opts)
}

// merge merges the presorted sources to the output, holding only the current
// line of each. The first lines of all sources are read before the output is
// opened. On ties, the earliest source goes first.
func (p *Prog) merge(ctx context.Context, srcs []*mergeSource, opts options) error {
	heap := make([]int, 0, len(srcs))
	for i, s := range srcs {
		if err := s.advance(opts); err != nil {
			return p.readError(ctx, s.in, err)
		}
		if s.ok {
			heap = append(heap, i)
		}
	}
	less := func(i, j int) bool {
		if c := opts.compareLines(srcs[heap[i]].line, srcs[heap[j]].line); c != 0 {
			return c < 0
		}
		return heap[i] < heap[j]
	}
	down := func(i int) {
		for {
			least := i
			for _, c := range [2]int{2*i + 1, 2*i + 2} {
				if c < len(heap) && less(c, least) {
					least = c
				}
			}
			if least == i {
				return
			}
			heap[i], heap[least] = heap[least], heap[i]
			i = least
		}
	}
	for i := len(heap)/2 - 1; i >= 0; i-- {
		down(i)
	}

	out, err := p.openOutput(ctx, opts)
	if err != nil {
		return err
	}
	return p.finish(ctx, out, func() error {
		delim := opts.delimiter()
		var prev sortLine
		var prevBuf []byte
		prevKeys := make([]keyRange, len(opts.keys))
		for n := 0; len(heap) > 0; n++ {
			if n%1024 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			s := srcs[heap[0]]
			// With -u, each line is compared with the previous merged line.
			if !opts.unique || n == 0 || !opts.equalKeys(prev, s.line) {
				if _, err := out.Write(s.line.data); err != nil {
					return err
				}
				if err := out.WriteByte(delim); err != nil {
					return err
				}
			}
			if opts.unique {
				prevBuf = append(prevBuf[:0], s.line.data...)
				copy(prevKeys, s.line.keys)
				prev = sortLine{data: prevBuf, keys: prevKeys}
			}
			if err := s.advance(opts); err != nil {
				return &input.ReadError{Label: s.in.Label(), Err: err}
			}
			if !s.ok {
				heap[0] = heap[len(heap)-1]
				heap = heap[:len(heap)-1]
			}
			down(0)
		}
		return nil
	}())
}
