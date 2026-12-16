// Package uudecode implements the POSIX uudecode utility.
//
// It scans the input for the output of uuencode, in the historical format or
// in the base64 one, and recreates the file it holds: on the pathname of the
// "begin" header, or on the standard output when the pathname is "-" or
// "/dev/stdout", or when -o says so.
package uudecode

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/basex"
	"charm.land/turtle/coreutils/internal/filemode"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/uux"
)

// Prog is the uudecode core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run decodes the uuencode output held by the input file, recreating the
// file it encodes. The standard input is used when no operand is given, and
// also when the operand is "-".
//
// Reading is interrupted when ctx is done, and the context error is
// returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "uudecode", usage, optSet, args); done {
		return err
	}
	outfile, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "uudecode", err)
	}
	if len(operands) > 1 {
		stdopts.Errorf(p.Runtime, "uudecode", "extra operand '%s'", operands[1])
		stdopts.TryHelp(p.Runtime, "uudecode")
		return &coreutils.ExitError{Code: 2}
	}

	in := input.Input{Stdin: true}
	if len(operands) == 1 {
		in = input.New(operands[0])
	}
	if !in.Stdin && in.Name == "" {
		stdopts.Errorf(p.Runtime, "uudecode", "invalid zero-length file name")
		return &coreutils.ExitError{Code: 1}
	}
	r, err := input.Open(p.Runtime, ctx, in)
	if err != nil {
		stdopts.Errorf(p.Runtime, "uudecode", "%s: %v", in.Label(), patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1, Err: err}
	}
	defer r.Close()

	return p.decode(ctx, bufio.NewReader(r), in, outfile)
}

// decode scans the input for an uuencode output and recreates the file it
// holds. A nil outfile means -o wasn't given, and the header names the file.
func (p *Prog) decode(ctx context.Context, br *bufio.Reader, in input.Input, outfile *string) error {
	header, err := scanHeader(ctx, br)
	switch {
	case err == nil:
	case errors.Is(err, errNoBegin):
		stdopts.Errorf(p.Runtime, "uudecode", "%s: no 'begin' line", in.Label())
		return &coreutils.ExitError{Code: 1, Err: err}
	case ctx.Err() != nil:
		return ctx.Err()
	default:
		stdopts.Errorf(p.Runtime, "uudecode", "%s: %v", in.Label(), patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1, Err: err}
	}

	spec, err := filemode.Parse(header.Mode)
	if err != nil {
		stdopts.Errorf(p.Runtime, "uudecode", "%s: %v", in.Label(), err)
		return &coreutils.ExitError{Code: 1, Err: err}
	}
	// Only the file access permission bits of the header are restored, so
	// setuid, setgid and sticky bits never reach the created file.
	mode := spec(0, false, 0) & fs.ModePerm

	name := header.Name
	if outfile != nil {
		name = *outfile
	}
	if name == "" {
		stdopts.Errorf(p.Runtime, "uudecode", "invalid zero-length file name")
		return &coreutils.ExitError{Code: 1}
	}

	w, err := p.output(name, mode)
	if err != nil {
		stdopts.Errorf(p.Runtime, "uudecode", "%s: %v", name, patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1, Err: err}
	}
	err = p.decodeBody(ctx, br, w, header.Base64)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	switch {
	case w.err != nil:
		stdopts.Errorf(p.Runtime, "uudecode", "%s: %v", name, w.err)
		return &coreutils.ExitError{Code: 1, Err: w.err}
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errInvalidInput), errors.Is(err, basex.ErrInvalidInput), errors.Is(err, io.ErrUnexpectedEOF):
		stdopts.Errorf(p.Runtime, "uudecode", "%s: invalid input", in.Label())
		return &coreutils.ExitError{Code: 1}
	default:
		stdopts.Errorf(p.Runtime, "uudecode", "%s: %v", in.Label(), patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1, Err: err}
	}
}

// decodeBody decodes the body which follows the header: lines of the
// historical encoding up to the terminator, or base64 up to a line holding
// "====". Empty lines are invalid, as is an "end" line without a terminator
// before it: POSIX requires the zero-length line first.
func (p *Prog) decodeBody(ctx context.Context, br *bufio.Reader, w io.Writer, base64 bool) error {
	if base64 {
		return basex.Base64.Decode(ctx, w, &bodyReader{br: br}, true)
	}
	var data []byte
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := readLine(br)
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		trimmed := trimLine(line)
		if len(trimmed) == 0 || string(trimmed) == "end" {
			// POSIX requires a line holding only a space or backquote
			// before the end line, and no empty lines in between.
			return errInvalidInput
		}
		var last bool
		var derr error
		data, last, derr = uux.DecodeLine(data[:0], trimmed)
		if derr != nil {
			return errInvalidInput
		}
		if len(data) > 0 {
			if _, werr := w.Write(data); werr != nil {
				return werr
			}
		}
		if last {
			return nil
		}
	}
}

// readLine reads a line from br, newline included. The returned slice is
// only valid until the next read, unless the line outgrows the buffer of br.
func readLine(br *bufio.Reader) ([]byte, error) {
	line, err := br.ReadSlice('\n')
	if !errors.Is(err, bufio.ErrBufferFull) {
		return line, err
	}
	long := slices.Clone(line)
	for errors.Is(err, bufio.ErrBufferFull) {
		line, err = br.ReadSlice('\n')
		long = append(long, line...)
	}
	return long, err
}

// scanHeader reads lines from br until the "begin" line of an uuencode
// output shows up, skipping over any leading text.
func scanHeader(ctx context.Context, br *bufio.Reader) (uux.Header, error) {
	for {
		if err := ctx.Err(); err != nil {
			return uux.Header{}, err
		}
		line, err := readLine(br)
		if header, ok := uux.ParseHeader(string(trimLine(line))); ok {
			return header, nil
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				if cerr := ctx.Err(); cerr != nil {
					return uux.Header{}, cerr
				}
				return uux.Header{}, errNoBegin
			}
			return uux.Header{}, err
		}
	}
}

// output returns the writer the decoded file is written to: the standard
// output when the pathname is one of the magic cookies, or a recreated file
// otherwise.
func (p *Prog) output(name string, mode fs.FileMode) (*errWriter, error) {
	if name == "-" || name == "/dev/stdout" {
		if p.Stdout == nil {
			return nil, errors.New("no standard output available")
		}
		return &errWriter{w: output.Stdout(p.Runtime, "uudecode")}, nil
	}
	if p.FS == nil {
		return nil, errors.New("no file system available")
	}
	path := p.FsName(name)
	f, err := p.FS.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return nil, err
	}
	chmod := func() { _ = p.FS.Chmod(path, mode) }
	return &errWriter{w: output.Open(p.Runtime, "uudecode", f), chmod: chmod}, nil
}

// errNoBegin reports an input which ends before any "begin" line.
var errNoBegin = errors.New("no 'begin' line")

// errInvalidInput reports a body line that can't be decoded.
var errInvalidInput = errors.New("invalid input")

// bodyReader reads the lines of a base64 body from br, ending the stream at
// a line holding "====". An end of the input before the terminator is
// reported as an unexpected EOF.
type bodyReader struct {
	br   *bufio.Reader
	rest []byte
	err  error
}

// Read implements io.Reader, filling p with as many lines as fit.
func (r *bodyReader) Read(p []byte) (int, error) {
	n := copy(p, r.rest)
	r.rest = r.rest[n:]
	for n < len(p) && r.err == nil {
		line, err := readLine(r.br)
		if string(trimLine(line)) == "====" {
			r.err = io.EOF
			break
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			r.err = err
			break
		}
		c := copy(p[n:], line)
		n += c
		if c < len(line) {
			// p is full, so br isn't read again before rest is drained.
			r.rest = line[c:]
		}
	}
	if n > 0 {
		return n, nil
	}
	return 0, r.err
}

// trimLine drops the newline which ends a line, accepting the CRLF ending
// of Windows too.
func trimLine(line []byte) []byte {
	return bytes.TrimRight(line, "\r\n")
}

// longOptions maps the long options of uudecode to the short ones they
// stand for.
var longOptions = map[string]rune{
	"output-file": 'o',
}

// optSet describes the options of uudecode.
var optSet = getopt.Set{Valued: "o", Long: longOptions}

// usage describes the options of uudecode.
const usage = `Usage: uudecode [-o OUTFILE] [file]
Scan the input for the output of uuencode and recreate the file it holds,
on the standard output when the pathname of its header is '-' or
'/dev/stdout'.

  -o, --output-file=OUTFILE
         write the decoded file to OUTFILE, instead of the pathname of the
         header
` + stdopts.Tail

// parseFlags parses the options and operands. The -o option takes a pathname
// option-argument, either attached or in the next argument, and the last one
// given wins. Option parsing stops at the first operand or at "--".
func parseFlags(args []string) (outfile *string, operands []string, err error) {
	operands, err = optSet.Parse(args, func(opt rune, value string) error {
		if opt != 'o' {
			return getopt.InvalidOption(opt)
		}
		outfile = &value
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return outfile, operands, nil
}

// errWriter records the first write error, so a read error isn't mistaken
// for one.
type errWriter struct {
	w     *output.Writer
	err   error
	chmod func()
}

// Write implements io.Writer.
func (w *errWriter) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	if err != nil && w.err == nil {
		w.err = err
	}
	return n, err
}

// Close flushes the output, recording a failure as a write error, then
// closes the file and sets its mode bits, which POSIX demands not to be
// treated as an error when it fails.
func (w *errWriter) Close() error {
	err := w.w.Close()
	if errors.As(err, new(*output.WriteError)) {
		if w.err == nil {
			w.err = err
		}
		return nil
	}
	if err == nil && w.chmod != nil {
		w.chmod()
	}
	return err
}

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)
