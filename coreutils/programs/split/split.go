// Package split implements the GNU split utility.
//
// It writes pieces of the input file to files named after a prefix and a
// suffix ("xaa", "xab", ... by default; digits or hexadecimal digits with -d
// or -x), either by line count, by byte count, by complete lines per size,
// or by a number of chunks. The --filter and --separator options of the GNU
// manual are not supported, and the suffix length doesn't grow automatically
// when the suffixes run out.
package split

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/numparse"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/sizeparse"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/internal/textutil"
	"charm.land/turtle/fsx"
)

// Prog is the split core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run reads the input file and writes its pieces, returning an exit status
// of 2 for invalid usage and 1 for any processing error. The k/n forms of
// -n write their chunk to the standard output instead of to a file.
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "split", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "split", err)
	}
	if len(operands) > 2 {
		stdopts.Errorf(p.Runtime, "split", "extra operand '%s'", operands[2])
		stdopts.TryHelp(p.Runtime, "split")
		return &coreutils.ExitError{Code: 2}
	}
	name := "-"
	prefix := "x"
	if len(operands) >= 1 {
		name = operands[0]
	}
	if len(operands) == 2 {
		prefix = operands[1]
	}
	if p.FS == nil {
		stdopts.Errorf(p.Runtime, "split", "no file system available")
		return &coreutils.ExitError{Code: 1}
	}
	var inputInfo fs.FileInfo
	if in := input.New(name); !in.Stdin {
		// A missing input is reported when it's opened.
		inputInfo, _ = fs.Stat(p.FS, p.FsName(name))
	}
	w := &pieceWriter{
		ctx: ctx, rt: p.Runtime, prefix: prefix, suffixLen: opts.suffixLen,
		numeric: opts.numeric, hex: opts.hex, from: opts.from, count: opts.from,
		addSuffix: opts.addSuffix, input: inputInfo,
	}
	if len(coreutils.FsBase(prefix))+opts.suffixLen+len(opts.addSuffix) > nameMax {
		stdopts.Errorf(p.Runtime, "split", "%s: file name too long", w.nextName())
		return &coreutils.ExitError{Code: 1}
	}

	r, err := input.Open(p.Runtime, ctx, input.New(name))
	if err != nil {
		stdopts.Errorf(p.Runtime, "split", "%s: %v", name, patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1}
	}
	defer r.Close()

	switch {
	case opts.chunks != nil:
		err = p.splitChunks(ctx, r, w, opts)
	case opts.lineBytes >= 0:
		err = splitLineBytes(ctx, r, w, opts.lineBytes)
	case opts.bytes >= 0:
		err = splitBytes(ctx, r, w, opts.bytes)
	default:
		err = splitLines(ctx, r, w, opts.lines)
	}
	if err != nil {
		var writeErr *writeError
		var readErr *readError
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errSuffixesExhausted):
			stdopts.Errorf(p.Runtime, "split", "%v", err)
		case errors.As(err, &writeErr):
			return stdopts.ReportWriteErrorf(p.Runtime, "split", 1, writeErr.err, "%s: %v", writeErr.name, patherr.Unwrap(writeErr.err))
		case errors.As(err, &readErr):
			stdopts.Errorf(p.Runtime, "split", "%s: %v", name, patherr.Unwrap(readErr.err))
		default:
			stdopts.Errorf(p.Runtime, "split", "%v", err)
		}
		return &coreutils.ExitError{Code: 1, Err: err}
	}
	return nil
}

// nameMax is the assumed NAME_MAX limit of the output directory.
const nameMax = 255

// pieceWriter creates the output files and keeps track of the suffixes.
type pieceWriter struct {
	ctx       context.Context
	rt        *coreutils.Runtime
	prefix    string
	suffixLen int
	numeric   bool // -d: decimal digits
	hex       bool // -x: hexadecimal digits
	from      int64
	addSuffix string
	count     int64 // the suffix number of the current piece
	cur       piece
	input     fs.FileInfo // nil for the standard input
}

// piece is an output file and the buffer of its writes.
type piece struct {
	name string
	file io.WriteCloser
	buf  *bufio.Writer
}

func (pc *piece) write(data []byte) error {
	if _, err := pc.buf.Write(data); err != nil {
		return &writeError{name: pc.name, err: err}
	}
	return nil
}

// close flushes and closes the file, if open.
func (pc *piece) close() error {
	if pc.file == nil {
		return nil
	}
	err := pc.buf.Flush()
	if cerr := pc.file.Close(); err == nil {
		err = cerr
	}
	pc.file = nil
	if err != nil {
		return &writeError{name: pc.name, err: err}
	}
	return nil
}

// errSuffixesExhausted signals that no more suffixes can be formed.
var errSuffixesExhausted = errors.New("output file suffixes exhausted")

// base returns the size of the suffix alphabet.
func (w *pieceWriter) base() int64 {
	switch {
	case w.numeric:
		return 10
	case w.hex:
		return 16
	default:
		return 26
	}
}

// digit renders one digit of the suffix alphabet.
func (w *pieceWriter) digit(v int64) byte {
	switch {
	case w.numeric:
		return byte('0' + v)
	case w.hex:
		return "0123456789abcdef"[v]
	default:
		return byte('a' + v)
	}
}

// nextName returns the output name for the current count.
func (w *pieceWriter) nextName() string {
	suffix := make([]byte, w.suffixLen)
	n := w.count
	for i := w.suffixLen - 1; i >= 0; i-- {
		suffix[i] = w.digit(n % w.base())
		n /= w.base()
	}
	return w.prefix + string(suffix) + w.addSuffix
}

// open creates the file for the current count, closing the previous one if
// any. The count advances, so the next piece is named after the next
// suffix.
func (w *pieceWriter) open() error {
	if err := w.close(); err != nil {
		return err
	}
	name, f, err := w.openFile()
	if err != nil {
		return err
	}
	w.cur.file, w.cur.name = f, name
	if w.cur.buf == nil {
		w.cur.buf = bufio.NewWriterSize(f, pieceBuffer)
	} else {
		w.cur.buf.Reset(f)
	}
	return nil
}

// openAt creates the file of piece n, relative to the first suffix, as a
// piece of its own, apart from the current one.
func (w *pieceWriter) openAt(n int64, bufSize int) (*piece, error) {
	w.count = w.from + n
	name, f, err := w.openFile()
	if err != nil {
		return nil, err
	}
	return &piece{name: name, file: f, buf: bufio.NewWriterSize(f, bufSize)}, nil
}

// pieceBuffer is the size of the write buffer of a piece.
const pieceBuffer = 64 * 1024

// openFile creates the file for the current count and advances it.
func (w *pieceWriter) openFile() (string, io.WriteCloser, error) {
	if w.count-w.from >= intPow(int(w.base()), w.suffixLen) {
		return "", nil, errSuffixesExhausted
	}
	name := w.nextName()
	if fi, err := fs.Stat(w.rt.FS, w.rt.FsName(name)); err == nil && sameFile(fi, w.input) {
		return "", nil, &overwriteError{name: name}
	}
	f, err := output.Create(w.rt, w.ctx, name)
	if err != nil {
		return "", nil, &writeError{name: name, err: err}
	}
	w.count++
	return name, f, nil
}

// begin switches to the piece of the given number, which is relative to the
// first suffix. The piece's file is created lazily, by the first write, or
// by create when it must exist even empty.
func (w *pieceWriter) begin(piece int64) error {
	if err := w.close(); err != nil {
		return err
	}
	w.count = w.from + piece
	return nil
}

// create opens the file of the current piece without writing to it.
func (w *pieceWriter) create() error {
	return w.open()
}

// write appends data to the current piece, opening one first if needed.
func (w *pieceWriter) write(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if w.cur.file == nil {
		if err := w.open(); err != nil {
			return err
		}
	}
	return w.cur.write(data)
}

// close closes the current piece, if any, so the next write starts a new
// one.
func (w *pieceWriter) close() error {
	return w.cur.close()
}

// splitLines writes pieces of at most n lines each.
func splitLines(ctx context.Context, r io.Reader, w *pieceWriter, n int64) error {
	var count int64
	if err := textutil.Each(ctx, r, '\n', func(line []byte) error {
		if count == n {
			if err := w.close(); err != nil {
				return err
			}
			count = 0
		}
		if err := w.write(line); err != nil {
			return err
		}
		count++
		return nil
	}); err != nil {
		return readSide(err)
	}
	return w.close()
}

// readSide marks err as coming from reading the input, unless it came from
// writing a piece: the record callbacks only return write errors.
func readSide(err error) error {
	var writeErr *writeError
	var overwriteErr *overwriteError
	if errors.As(err, &writeErr) || errors.As(err, &overwriteErr) || errors.Is(err, errSuffixesExhausted) {
		return err
	}
	return &readError{err: err}
}

// splitBytes writes pieces of at most n bytes each.
func splitBytes(ctx context.Context, r io.Reader, w *pieceWriter, n int64) error {
	buf := make([]byte, 32*1024)
	var remaining int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		nr, err := r.Read(buf)
		data := buf[:nr]
		for len(data) > 0 {
			if remaining == 0 {
				if err := w.close(); err != nil {
					return err
				}
				remaining = n
			}
			chunk := min(int64(len(data)), remaining)
			if err := w.write(data[:chunk]); err != nil {
				return err
			}
			data = data[chunk:]
			remaining -= chunk
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return &readError{err: err}
		}
	}
	return w.close()
}

// splitLineBytes writes pieces holding as many complete lines as fit in n
// bytes. A line longer than n bytes is broken into multiple pieces.
func splitLineBytes(ctx context.Context, r io.Reader, w *pieceWriter, n int64) error {
	var size int64
	if err := textutil.Each(ctx, r, '\n', func(line []byte) error {
		if size > 0 && size+int64(len(line)) > n {
			if err := w.close(); err != nil {
				return err
			}
			size = 0
		}
		for off := 0; off < len(line); {
			chunk := line[off:]
			if size+int64(len(chunk)) > n {
				chunk = chunk[:max(n-size, 0)]
			}
			if len(chunk) == 0 {
				if err := w.close(); err != nil {
					return err
				}
				size = 0
				continue
			}
			if err := w.write(chunk); err != nil {
				return err
			}
			size += int64(len(chunk))
			off += len(chunk)
		}
		return nil
	}); err != nil {
		return readSide(err)
	}
	return w.close()
}

// options holds the parsed command line options.
type options struct {
	lines     int64
	bytes     int64
	lineBytes int64
	chunks    *chunkSpec
	suffixLen int
	numeric   bool
	hex       bool
	from      int64
	addSuffix string
	elide     bool
}

// longOptions maps the long options of split to the short ones they stand
// for.
var longOptions = map[string]rune{
	"bytes":             'b',
	"lines":             'l',
	"line-bytes":        'C',
	"number":            'n',
	"suffix-length":     'a',
	"numeric-suffixes":  'd',
	"hex-suffixes":      'x',
	"elide-empty-files": 'e',
	"additional-suffix": optAddSuffix,
}

// optAddSuffix is a rune which no short option can reach, so
// --additional-suffix stays long-only.
const optAddSuffix rune = 0x100

// optSet describes the options of split.
var optSet = getopt.Set{
	Valued:   "ablnC" + string(optAddSuffix),
	Optional: "dx",
	Long:     longOptions,
}

// usage describes the options of split.
const usage = `Usage: split [OPTION]... [FILE [PREFIX]]
Output pieces of FILE to PREFIXaa, PREFIXab, ...;
default FILE is stdin and default PREFIX is 'x'.

  -a, --suffix-length=N
         generate suffixes of length N (default 2)
  -b, --bytes=SIZE
         put SIZE bytes per output file
  -C, --line-bytes=SIZE
         put at most SIZE bytes of lines per output file
  -d, --numeric-suffixes[=FROM]
         use numeric suffixes instead of alphabetic; FROM changes the start
         value (default 0)
  -e, --elide-empty-files
         do not generate empty output files
  -l, --lines=NUMBER
         put NUMBER lines per output file
  -n, --number=CHUNKS
         generate CHUNKS output files
  -x, --hex-suffixes[=FROM]
         like -d, but use hexadecimal suffixes
      --additional-suffix=SUFFIX
         append SUFFIX to file names
` + stdopts.Tail

// parseFlags parses the command line options. Option parsing stops at the
// first operand or at "--". The -d and -x options take an optional attached
// starting number.
func parseFlags(args []string) (options, []string, error) {
	opts := options{lines: 1000, bytes: -1, lineBytes: -1, suffixLen: 2}
	var mode byte
	operands, err := optSet.Parse(expandSuffixOpts(args), func(opt rune, value string) error {
		switch opt {
		case 'a':
			n, err := strconv.ParseInt(value, 10, 0)
			if err != nil || n < 0 || !numparse.AllDigits(value) {
				return fmt.Errorf("invalid suffix length: '%s'", value)
			}
			// A length of zero selects the default length, as if -a was
			// not given.
			opts.suffixLen = 2
			if n > 0 {
				opts.suffixLen = int(n)
			}
		case 'b':
			if mode != 0 {
				return errors.New("cannot split in more than one way")
			}
			mode = 'b'
			n, err := sizeparse.Parse(value)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid number of bytes: '%s'", value)
			}
			opts.bytes = n
		case 'l':
			if mode != 0 {
				return errors.New("cannot split in more than one way")
			}
			mode = 'l'
			n, err := numparse.Unsigned(value)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid number of lines: '%s'", value)
			}
			opts.lines = n
		case 'C':
			if mode != 0 {
				return errors.New("cannot split in more than one way")
			}
			mode = 'C'
			n, err := sizeparse.Parse(value)
			if err != nil || n < 1 {
				return fmt.Errorf("invalid number of bytes: '%s'", value)
			}
			opts.lineBytes = n
		case 'n':
			if mode != 0 {
				return errors.New("cannot split in more than one way")
			}
			mode = 'n'
			spec, err := parseChunks(value)
			if err != nil {
				return err
			}
			opts.chunks = &spec
		case 'd', 'x':
			if opt == 'd' && opts.hex || opt == 'x' && opts.numeric {
				return errors.New("cannot combine -d and -x")
			}
			if value != "" {
				n, err := numparse.Unsigned(value)
				if err != nil || n < 0 {
					return fmt.Errorf("invalid suffix number: '%s'", value)
				}
				opts.from = n
			}
			if opt == 'd' {
				opts.numeric = true
			} else {
				opts.hex = true
			}
		case 'e':
			opts.elide = true
		case optAddSuffix:
			if strings.Contains(value, "/") {
				return fmt.Errorf("additional suffix contains slash: '%s'", value)
			}
			opts.addSuffix = value
		default:
			return getopt.InvalidOption(opt)
		}
		return nil
	})
	if err != nil {
		return options{}, nil, err
	}
	return opts, operands, nil
}

// expandSuffixOpts rewrites the short -d and -x options into their long
// forms when they carry an attached starting number, like "-d5", since the
// number may only be attached, never separated.
func expandSuffixOpts(args []string) []string {
	out := make([]string, 0, len(args))
	operands := false
	for _, arg := range args {
		if operands || arg == "" || arg == "-" || arg == "--" || !strings.HasPrefix(arg, "-") {
			operands = true
			out = append(out, arg)
			continue
		}
		if strings.HasPrefix(arg, "--") || !strings.ContainsAny(arg, "dx") {
			out = append(out, arg)
			continue
		}
		body := arg[1:]
		var group []byte
		flush := func() {
			if len(group) > 0 {
				out = append(out, "-"+string(group))
			}
		}
		expanded := false
		for i := 0; i < len(body) && !expanded; i++ {
			c := body[i]
			if strings.ContainsRune("ablnC", rune(c)) {
				// A valued option: the rest of the group is its
				// argument, and the whole option stays as it is.
				out = append(out, arg)
				group = nil
				break
			}
			if c != 'd' && c != 'x' {
				group = append(group, c)
				continue
			}
			flush()
			long := "numeric-suffixes"
			if c == 'x' {
				long = "hex-suffixes"
			}
			if rest := body[i+1:]; rest != "" {
				// Anything attached is the starting number.
				out = append(out, "--"+long+"="+rest)
			} else {
				out = append(out, "--"+long)
			}
			group = nil
			if i+1 < len(body) {
				expanded = true
			}
		}
		if group != nil {
			flush()
		}
	}
	return out
}

// parseChunks parses a -n operand: n, k/n, l/n, l/k/n, r/n or r/k/n.
func parseChunks(value string) (chunkSpec, error) {
	parts := strings.Split(value, "/")
	spec := chunkSpec{mode: 'b'}
	switch parts[0] {
	case "l", "r":
		spec.mode = parts[0][0]
		parts = parts[1:]
	}
	var nStr, kStr string
	switch len(parts) {
	case 1:
		nStr = parts[0]
	case 2:
		kStr, nStr = parts[0], parts[1]
	default:
		return chunkSpec{}, fmt.Errorf("invalid number of chunks: '%s'", value)
	}
	n, err := numparse.Unsigned(nStr)
	if err != nil || n < 1 || n > 1<<31 {
		return chunkSpec{}, fmt.Errorf("invalid number of chunks: '%s'", value)
	}
	spec.n = n
	if kStr != "" {
		k, err := numparse.Unsigned(kStr)
		if err != nil || k < 1 || k > n {
			return chunkSpec{}, fmt.Errorf("invalid chunk number: '%s'", value)
		}
		spec.k = k
	}
	return spec, nil
}

// intPow returns base**exp.
func intPow(base, exp int) int64 {
	result := int64(1)
	for range exp {
		result *= int64(base)
	}
	return result
}

// readError marks an error as coming from reading the input.
type readError struct {
	err error
}

// Error implements the error interface.
func (e *readError) Error() string {
	return e.err.Error()
}

// Unwrap implements the interface to make readError unwrapable.
func (e *readError) Unwrap() error {
	return e.err
}

// overwriteError reports an output piece named like the input file, which
// would truncate the input before it's read.
type overwriteError struct {
	name string
}

// Error implements the error interface.
func (e *overwriteError) Error() string {
	return fmt.Sprintf("'%s' would overwrite input; aborting", e.name)
}

// sameFile reports whether two stat results describe the same file. The
// memory file system shares entries between links, while the operating system
// one compares their device and inode numbers.
func sameFile(a, b fs.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	if os.SameFile(a, b) {
		return true
	}
	ma, aok := a.Sys().(*fsx.MemoryFile)
	mb, bok := b.Sys().(*fsx.MemoryFile)
	return aok && bok && ma == mb
}

// writeError marks an error as coming from writing to an output file.
type writeError struct {
	name string
	err  error
}

// Error implements the error interface.
func (e *writeError) Error() string {
	return e.err.Error()
}

// Unwrap implements the interface to make writeError unwrapable.
func (e *writeError) Unwrap() error {
	return e.err
}

var _ coreutils.Program = (*Prog)(nil)
