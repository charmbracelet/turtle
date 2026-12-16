// Package backscan finds the records of an input from its end, as tac and
// tail -r write them, reading a seekable file backwards one block at a time.
package backscan

import (
	"bytes"
	"context"
	"io"
)

// blockSize is how much of a file is read at once, going backwards.
var blockSize = 64 * 1024

// scanner finds the records of an input from its end. The data held, from
// the input offset pos, ends where the record being gathered ends; a file is
// read in front of it one block at a time, while an input held whole is
// scanned in place.
type scanner struct {
	f   io.ReadSeeker // nil when buf holds the whole input
	pos int64         // input offset of buf[off]
	buf []byte
	off int // start of the data held in buf
	n   int // length of the data held
}

// File calls emit with each record of the size bytes of f, reading them
// backwards, as [Data] does.
func File(ctx context.Context, f io.ReadSeeker, size int64, sep []byte, before bool, emit func([]byte) error) error {
	s := &scanner{f: f, pos: size}
	return s.records(ctx, sep, before, emit)
}

// Data calls emit with each record of data, last first, the separator sep
// ending each one, or beginning it with before. Separators match
// right-aligned and without overlapping, as found scanning backwards. The
// first record, before any separator, is emitted last, even when empty. The
// record is only valid until emit returns. An error of emit stops the scan
// and is returned. sep must not be empty.
func Data(ctx context.Context, data, sep []byte, before bool, emit func([]byte) error) error {
	s := &scanner{buf: data, n: len(data)}
	return s.records(ctx, sep, before, emit)
}

func (s *scanner) records(ctx context.Context, sep []byte, before bool, emit func([]byte) error) error {
	if len(sep) == 0 {
		panic("backscan: empty separator")
	}
	end := s.pos + int64(s.n) // a separator must end by end
	hi := end                 // the part left to scan ends at hi
	for {
		if j := bytes.LastIndex(s.buf[s.off:s.off+int(hi-s.pos)], sep); j >= 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			at := s.pos + int64(j)
			cut := at
			if !before {
				cut += int64(len(sep))
			}
			if err := emit(s.buf[s.off+int(cut-s.pos) : s.off+s.n]); err != nil {
				return err
			}
			s.n = int(cut - s.pos)
			end, hi = at, at
			continue
		}
		if s.f == nil || s.pos == 0 {
			return emit(s.buf[s.off : s.off+s.n])
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		k, err := s.load()
		if err != nil {
			return err
		}
		// Only separators starting in the new block are left to find.
		hi = min(end, s.pos+int64(k+len(sep)-1))
	}
}

// load reads the block before the data held, returning its length.
func (s *scanner) load() (int, error) {
	k := int(min(int64(blockSize), s.pos))
	if s.off < k {
		buf := s.buf
		if need := k + s.n; need > len(buf) {
			buf = make([]byte, max(need, 2*len(buf)))
		}
		copy(buf[len(buf)-s.n:], s.buf[s.off:s.off+s.n])
		s.buf, s.off = buf, len(buf)-s.n
	}
	s.off -= k
	s.pos -= int64(k)
	s.n += k
	if _, err := s.f.Seek(s.pos, io.SeekStart); err != nil {
		return 0, err
	}
	if _, err := io.ReadFull(s.f, s.buf[s.off:s.off+k]); err != nil {
		return 0, err
	}
	return k, nil
}
