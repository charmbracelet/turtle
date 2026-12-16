package sed

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"

	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
)

// source reads records from the input files, or the standard input when no
// files are given. A one-record lookahead tells whether the current record
// is the last one, for the `$` address. An input file that can't be opened
// is reported and skipped, as GNU sed does.
type source struct {
	p     *Prog
	ctx   context.Context
	res   *runResult
	paths []string
	idx   int
	r     *bufio.Reader
	file  io.Closer
	sep   byte
	// name is the file the reader holds, and readName the one the record
	// last fetched came from, which the lookahead of another file may
	// already have moved past.
	name     string
	readName string

	buf     []byte
	bufName string
	has     bool
	bufTerm bool
	// err holds an error hit by the lookahead fetch, so that the record
	// read before it isn't lost: it is returned on the following fetches
	// until the input ends.
	err error
}

func (p *Prog) newSource(ctx context.Context, res *runResult, files []string, o *options) *source {
	paths := make([]string, len(files))
	copy(paths, files)
	if len(paths) == 0 {
		paths = []string{"-"}
	}
	sep := textutil.Delim(o.nullData)
	return &source{p: p, ctx: ctx, res: res, paths: paths, sep: sep}
}

// next returns the next record of input, without its terminating separator,
// the name of the file it came from, and whether it is the last one. An
// error hit by the lookahead fetch of the previous call keeps the record
// read before it: the record is returned, and the error follows it on the
// next fetch.
func (s *source) next() (line []byte, name string, last, hasTerm bool, err error) {
	line, hasTerm, err = s.fetch()
	if err != nil {
		return nil, "", false, false, err
	}
	name = s.readName
	peek, peekTerm, perr := s.fetch()
	switch perr {
	case nil:
		s.buf, s.has, s.bufTerm, s.bufName = peek, true, peekTerm, s.readName
		return line, name, false, hasTerm, nil
	case io.EOF:
		return line, name, true, hasTerm, nil
	default:
		s.err = perr // the record was read fine, so the error can wait
		return line, name, false, hasTerm, nil
	}
}

// fetch returns the next record of input and whether it had a terminating
// separator, taking the lookahead record first and moving to the next input
// file when the current one ends.
func (s *source) fetch() ([]byte, bool, error) {
	if s.err != nil {
		return nil, false, s.err // the stashed lookahead error is due
	}
	if s.has {
		s.has = false
		line, term, name := s.buf, s.bufTerm, s.bufName
		s.buf, s.bufTerm, s.bufName = nil, false, ""
		s.readName = name
		return line, term, nil
	}
	for {
		if s.r == nil {
			if s.idx >= len(s.paths) {
				return nil, false, io.EOF
			}
			name := s.paths[s.idx]
			s.idx++
			rc, err := s.open(name)
			if err != nil {
				stdopts.Errorf(s.p.Runtime, "sed", "%v", err)
				s.res.openFailed = true
				continue // the remaining files still get their turn
			}
			s.name = name
			s.r = bufio.NewReader(rc)
			s.file = rc
		}
		line, err := s.r.ReadBytes(s.sep)
		switch err {
		case nil:
			s.readName = s.name
			return textutil.TrimEOLCR(line[:len(line)-1], s.sep), true, nil
		case io.EOF:
			if len(line) > 0 {
				s.readName = s.name
				return line, false, nil // the file ends without one
			}
			s.close()
		default:
			return nil, false, fmt.Errorf("read error: %v", err)
		}
	}
}

// open returns a reader for an input file, with the standard input used when
// the name is "-" or one of its aliases.
func (s *source) open(name string) (io.ReadCloser, error) {
	if name == "-" || name == devStdin {
		if s.p.Stdin == nil {
			return nil, errors.New("no standard input available")
		}
		return io.NopCloser(s.p.Stdin), nil
	}
	if s.p.FS == nil {
		return nil, errors.New("no file system available")
	}
	f, err := s.p.FS.Open(s.p.FsName(name))
	if err != nil {
		return nil, fmt.Errorf("can't read %s: %v", name, patherr.Unwrap(err))
	}
	return f, nil
}

// close closes the current input file, when it's owned by the source.
func (s *source) close() {
	if s.file != nil {
		s.file.Close()
		s.file = nil
	}
	s.r = nil
	s.name = ""
}
