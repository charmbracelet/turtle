package split

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"

	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
)

// chunkSpec is the parsed -n operand: n chunks, optionally emitting only
// the k'th one, without splitting lines (l) or in a round-robin
// distribution (r).
type chunkSpec struct {
	mode byte // 'b' for bytes, 'l' for lines, 'r' for round-robin
	n    int64
	k    int64 // 1-based, 0 for all chunks
}

// splitChunks splits the input into the -n chunks, writing the pieces to
// files, or the selected chunk to the standard output when k is given. A
// regular file is streamed, sized by its status; any other input is read
// whole first, to learn its size, unless round robin, which needs none.
func (p *Prog) splitChunks(ctx context.Context, r io.Reader, w *pieceWriter, opts options) error {
	spec := *opts.chunks
	var total int64
	if fi := w.input; fi != nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		total = fi.Size()
	} else if spec.mode != 'r' {
		data, err := io.ReadAll(r)
		if err != nil {
			return &readError{err: err}
		}
		total, r = int64(len(data)), bytes.NewReader(data)
	}
	if spec.k == 0 {
		return writeChunks(ctx, w, r, total, spec, opts.elide)
	}
	out := output.Stdout(p.Runtime, "split")
	err := selectChunk(ctx, r, out, total, spec)
	if ferr := out.Flush(); err == nil && ferr != nil {
		err = &writeError{name: "-", err: ferr}
	}
	return err
}

// selectChunk writes the k'th chunk to out.
func selectChunk(ctx context.Context, r io.Reader, out *output.Writer, total int64, spec chunkSpec) error {
	write := func(data []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := out.Write(data); err != nil {
			return &writeError{name: "-", err: err}
		}
		return nil
	}
	switch spec.mode {
	case 'r':
		line := int64(-1)
		return eachLine(ctx, r, func(frag []byte, start bool) error {
			if start {
				line++
			}
			if line%spec.n != spec.k-1 {
				return nil
			}
			return write(frag)
		})
	case 'l':
		lo, hi := lineBound(total, spec.n, spec.k-1), lineBound(total, spec.n, spec.k)
		var offset int64
		if s := seeker(r); s != nil && lo > 0 {
			// The chunk takes the lines starting from lo on, so the
			// reading starts at the end of the line holding lo-1.
			if _, err := s.Seek(lo-1, io.SeekCurrent); err != nil {
				return &readError{err: err}
			}
			offset = lo - 1
		}
		inside := false
		return eachLine(ctx, r, func(frag []byte, start bool) error {
			if start {
				if offset >= hi {
					return errStop
				}
				inside = offset >= lo
			}
			offset += int64(len(frag))
			if !inside {
				return nil
			}
			return write(frag)
		})
	default:
		start, size := byteChunk(total, spec.n, spec.k-1)
		buf := make([]byte, 32*1024)
		if s := seeker(r); s != nil {
			if _, err := s.Seek(start, io.SeekCurrent); err != nil {
				return &readError{err: err}
			}
		} else if err := copyChunk(ctx, r, start, buf, func([]byte) error { return nil }); err != nil {
			return err
		}
		return copyChunk(ctx, r, size, buf, write)
	}
}

// seeker returns r as an io.Seeker when it's held in memory or reads a
// regular file which can seek, like GNU seeks to the chunk it selects.
func seeker(r io.Reader) io.Seeker {
	if s, ok := r.(io.Seeker); ok {
		return s
	}
	if rc, ok := r.(io.ReadCloser); ok {
		if f, _, ok := input.Regular(rc); ok {
			if s, ok := f.(io.Seeker); ok {
				return s
			}
		}
	}
	return nil
}

// writeChunks writes all the chunks to their pieces.
func writeChunks(ctx context.Context, w *pieceWriter, r io.Reader, total int64, spec chunkSpec, elide bool) error {
	switch spec.mode {
	case 'r':
		return roundRobin(ctx, w, r, spec, elide)
	case 'l':
		return lineChunks(ctx, w, r, total, spec, elide)
	default:
		return byteChunks(ctx, w, r, total, spec, elide)
	}
}

// copyChunk passes the next size bytes of r to write, fewer when r ends
// first.
func copyChunk(ctx context.Context, r io.Reader, size int64, buf []byte, write func([]byte) error) error {
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(buf[:min(int64(len(buf)), size)])
		if n > 0 {
			if werr := write(buf[:n]); werr != nil {
				return werr
			}
			size -= int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return &readError{err: err}
		}
	}
	return nil
}

// byteChunk returns the start and size of byte chunk c of n: the early
// chunks are one byte longer when the size isn't a multiple of n.
func byteChunk(total, n, c int64) (int64, int64) {
	base, rem := total/n, total%n
	size := base
	if c < rem {
		size++
	}
	return c*base + min(c, rem), size
}

// byteChunks splits the input into n byte ranges.
func byteChunks(ctx context.Context, w *pieceWriter, r io.Reader, total int64, spec chunkSpec, elide bool) error {
	buf := make([]byte, 32*1024)
	for i := range spec.n {
		if err := w.begin(i); err != nil {
			return err
		}
		_, size := byteChunk(total, spec.n, i)
		if size == 0 {
			if !elide {
				if err := w.create(); err != nil {
					return err
				}
			}
			continue
		}
		if err := copyChunk(ctx, r, size, buf, w.write); err != nil {
			return err
		}
	}
	return w.close()
}

// errStop ends the reading of lines early.
var errStop = errors.New("stop")

// eachLine passes the lines of r to fn, in fragments when they don't fit in
// the buffer; start reports whether frag begins a line.
func eachLine(ctx context.Context, r io.Reader, fn func(frag []byte, start bool) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	start := true
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		frag, err := br.ReadSlice('\n')
		if len(frag) > 0 {
			if ferr := fn(frag, start); ferr != nil {
				if ferr == errStop {
					return nil
				}
				return ferr
			}
		}
		switch {
		case err == nil:
			start = true
		case errors.Is(err, bufio.ErrBufferFull):
			start = false
		case errors.Is(err, io.EOF):
			return nil
		default:
			return &readError{err: err}
		}
	}
}

// lineBound returns where region i of n starts: the regions of line
// chunks are of approximately equal size, each holding the lines which start
// inside it.
func lineBound(total, n, i int64) int64 { return total * i / n }

// lineChunks splits the input into n line regions.
func lineChunks(ctx context.Context, w *pieceWriter, r io.Reader, total int64, spec chunkSpec, elide bool) error {
	var c, offset int64
	empty := true
	// finish ends the current region, creating its piece when empty.
	finish := func() error {
		if empty && !elide {
			if err := w.create(); err != nil {
				return err
			}
		}
		if err := w.close(); err != nil {
			return err
		}
		c++
		empty = true
		if c < spec.n {
			return w.begin(c)
		}
		return nil
	}
	if err := w.begin(0); err != nil {
		return err
	}
	err := eachLine(ctx, r, func(frag []byte, start bool) error {
		if start {
			for c < spec.n && offset >= lineBound(total, spec.n, c+1) {
				if err := finish(); err != nil {
					return err
				}
			}
			if c == spec.n {
				return errStop
			}
		}
		offset += int64(len(frag))
		empty = false
		return w.write(frag)
	})
	if err != nil {
		return err
	}
	for c < spec.n {
		if err := finish(); err != nil {
			return err
		}
	}
	return nil
}

// roundRobin distributes the lines to the chunks round-robin: line i goes
// to chunk i mod n. All the pieces are kept open, like GNU does, so a very
// large n can run out of file descriptors. The pieces are created in order,
// and a chunk which can't be created ends the creation of the ones after it,
// but the chunks before it are still completed.
func roundRobin(ctx context.Context, w *pieceWriter, r io.Reader, spec chunkSpec, elide bool) error {
	bufSize := int(min(max(16<<20/spec.n, 4<<10), 32<<10))
	var pieces []*piece
	defer func() {
		for _, pc := range pieces {
			if pc.file != nil {
				pc.file.Close()
			}
		}
	}()
	end := spec.n // the chunks from end on are dropped
	var openErr error
	line := int64(-1)
	err := eachLine(ctx, r, func(frag []byte, start bool) error {
		if start {
			line++
		}
		c := line % spec.n
		if c >= end {
			return nil
		}
		if c == int64(len(pieces)) {
			pc, err := w.openAt(c, bufSize)
			if err != nil {
				end, openErr = c, err
				return nil
			}
			pieces = append(pieces, pc)
		}
		return pieces[c].write(frag)
	})
	if err != nil {
		return err
	}
	for c := range end {
		if c == int64(len(pieces)) {
			if elide {
				break
			}
			pc, err := w.openAt(c, bufSize)
			if err != nil {
				return err
			}
			pieces = append(pieces, pc)
		}
		if err := pieces[c].close(); err != nil {
			return err
		}
	}
	return openErr
}
