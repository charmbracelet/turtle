// Package od implements the od core utility, with its GNU extensions.
package od

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/big"
	"strconv"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// Prog is the od core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run writes the input data in the requested representation.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	args = expandBare(args)
	if done, err := stdopts.Check(p.Runtime, "od", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		stdopts.Errorf(p.Runtime, "od", "%v", err)
		stdopts.TryHelp(p.Runtime, "od")
		return &coreutils.ExitError{Code: 1}
	}
	if opts.stringMin >= 0 && len(opts.types) > 0 {
		stdopts.Errorf(p.Runtime, "od", "no type may be specified when dumping strings")
		return &coreutils.ExitError{Code: 1}
	}
	files := traditionalOperands(operands, &opts)
	if opts.traditional && len(files) > 1 {
		stdopts.Errorf(p.Runtime, "od", "extra operand '%s'", files[1])
		stdopts.Errorf(p.Runtime, "od", "compatibility mode supports at most one file")
		stdopts.TryHelp(p.Runtime, "od")
		return &coreutils.ExitError{Code: 1}
	}
	if len(files) == 0 {
		files = []string{"-"}
	}
	var lay layout
	if opts.stringMin < 0 {
		var ok bool
		if lay, ok = p.layout(opts); !ok {
			return &coreutils.ExitError{Code: 1}
		}
	}
	src := &inputs{rt: p.Runtime, ctx: ctx, names: files}
	out := output.Stdout(p.Runtime, "od")
	err = p.dump(ctx, src, out, opts, lay)
	if cerr := src.Close(); err == nil {
		err = cerr
	}
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if ie, ok := errors.AsType[*inputError](err); ok {
		out.Errorf("%s: %v", ie.name, patherr.Unwrap(ie.err))
		err = &coreutils.ExitError{Code: 1}
	} else if errors.Is(err, errSkip) {
		out.Errorf("%v", err)
		err = &coreutils.ExitError{Code: 1}
	}
	return out.Finish(1, err)
}

var errSkip = errors.New("cannot skip past end of combined input")

// inputError is a failure to open, read or close the input named.
type inputError struct {
	name string
	err  error
}

func (e *inputError) Error() string { return e.name + ": " + e.err.Error() }

func (e *inputError) Unwrap() error { return e.err }

// inputs reads the named inputs one after the other, opening each only
// once the ones before it are exhausted.
type inputs struct {
	rt     *coreutils.Runtime
	ctx    context.Context
	names  []string
	cur    io.ReadCloser
	name   string
	opened bool
}

func (in *inputs) Read(b []byte) (int, error) {
	for {
		if err := in.next(); err != nil {
			return 0, err
		}
		n, err := in.cur.Read(b)
		if err == io.EOF {
			err = in.Close()
			if err == nil && n == 0 {
				continue
			}
		} else if err != nil {
			if in.ctx.Err() == nil {
				err = &inputError{in.name, err}
			}
			in.names = nil
		}
		return n, err
	}
}

// next opens the next input when none is open, and returns io.EOF when
// there's none left.
func (in *inputs) next() error {
	if in.cur != nil {
		return nil
	}
	if len(in.names) == 0 {
		return io.EOF
	}
	if err := in.ctx.Err(); err != nil {
		return err
	}
	in.name, in.names = in.names[0], in.names[1:]
	r, err := input.Open(in.rt, in.ctx, input.New(in.name))
	if err != nil {
		in.names = nil
		return &inputError{in.name, err}
	}
	in.cur, in.opened = r, true
	return nil
}

// skip skips n bytes of the inputs. Regular files are skipped by their size
// and sought in, the way GNU does, and anything else is read through.
func (in *inputs) skip(n uint64) error {
	for n > 0 {
		if err := in.next(); err == io.EOF {
			return errSkip
		} else if err != nil {
			return err
		}
		if f, size, ok := input.Regular(in.cur); ok {
			if s, ok := f.(io.Seeker); ok {
				if n >= uint64(size) {
					n -= uint64(size)
					if err := in.Close(); err != nil {
						return err
					}
					continue
				}
				if _, err := s.Seek(int64(n), io.SeekStart); err != nil {
					in.names = nil
					return &inputError{in.name, err}
				}
				return nil
			}
		}
		m, err := io.CopyN(io.Discard, in.cur, int64(min(n, math.MaxInt64)))
		n -= uint64(m)
		switch {
		case err == io.EOF:
			if err := in.Close(); err != nil {
				return err
			}
		case err != nil:
			in.names = nil
			if in.ctx.Err() != nil {
				return err
			}
			return &inputError{in.name, err}
		}
	}
	return nil
}

// Close closes the input being read, if any.
func (in *inputs) Close() error {
	if in.cur == nil {
		return nil
	}
	err := in.cur.Close()
	in.cur = nil
	if err != nil {
		in.names = nil
		return &inputError{in.name, err}
	}
	return nil
}

// traditionalOperands applies the [+OFFSET[.][b]] and [+LABEL[.][b]]
// operands of the second and third forms to opts, and returns the files
// left. The options of the first form hide them, unless --traditional
// brings them back.
func traditionalOperands(operands []string, opts *options) []string {
	files := operands
	if opts.modern && !opts.traditional {
		return files
	}
	switch len(files) {
	case 1:
		// A lone operand is an offset only with --traditional or a
		// leading +, never with a bare digit, which stays a file.
		if opts.traditional || (files[0] != "" && files[0][0] == '+') {
			if offset, ok := parseOldOffset(files[0]); ok {
				opts.skip = offset
				files = nil
			}
		}
	case 2:
		last := files[1]
		if last != "" && (last[0] == '+' || isDigit(last[0]) || opts.traditional) {
			if offset, ok := parseOldOffset(last); ok {
				// With --traditional, an operand before the offset is
				// one itself, and the offset becomes the label.
				if first, ok := parseOldOffset(files[0]); opts.traditional && ok {
					opts.skip, opts.label, opts.labelSet = first, offset, true
					files = nil
				} else {
					opts.skip = offset
					files = files[:1]
				}
			}
		}
	case 3:
		if opts.traditional {
			offset, ok := parseOldOffset(files[1])
			label, ok2 := parseOldOffset(files[2])
			if ok && ok2 {
				opts.skip, opts.label, opts.labelSet = offset, label, true
				files = files[:1]
			}
		}
	}
	return files
}

// dump writes the input of src from the offset of -j on, as much of it as
// -N allows.
func (p *Prog) dump(ctx context.Context, in *inputs, out *output.Writer, opts options, lay layout) error {
	if err := in.skip(opts.skip); err != nil {
		return err
	}
	var src io.Reader = in
	if opts.count >= 0 {
		src = io.LimitReader(src, opts.count)
	}
	r := bufio.NewReaderSize(src, 64*1024)
	if opts.stringMin >= 0 {
		return p.dumpStrings(r, out, opts)
	}
	if _, err := r.Peek(1); err == io.EOF {
		return p.writeAddress(out, opts.skip, '\n', opts)
	} else if err != nil {
		return p.endFailed(in, out, opts.skip, err, opts)
	}
	specs, blockSize := lay.specs, lay.blockSize
	block, previous := make([]byte, blockSize), make([]byte, blockSize)
	havePrevious, starred := false, false
	var line []byte
	offset := opts.skip
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		nbytes, err := io.ReadFull(r, block)
		switch err {
		case nil, io.ErrUnexpectedEOF:
		case io.EOF:
			return p.writeAddress(out, offset, '\n', opts)
		default:
			// The bytes read before a failing input are written first.
			if nbytes == 0 {
				return p.endFailed(in, out, offset, err, opts)
			}
		}
		readErr := err
		clear(block[nbytes:])
		if !opts.all && nbytes == blockSize && havePrevious && bytes.Equal(previous, block) {
			if !starred {
				if _, err := out.WriteString("*\n"); err != nil {
					return err
				}
				starred = true
			}
			offset += uint64(nbytes)
			continue
		}
		line = appendAddress(line[:0], offset, 0, opts)
		lead := len(line)
		for i, sp := range specs {
			if i > 0 {
				line = appendSpaces(line, lead)
			}
			line = appendType(line, block, nbytes, sp, opts.swap)
			line = append(line, '\n')
		}
		if _, err := out.Write(line); err != nil {
			return err
		}
		if readErr != nil && readErr != io.ErrUnexpectedEOF {
			return p.endFailed(in, out, offset+uint64(nbytes), readErr, opts)
		}
		previous, block = block, previous
		havePrevious, starred = true, false
		offset += uint64(nbytes)
	}
}

// endFailed ends a dump cut short by err with the offset reached, as GNU
// does unless no input was ever opened, and returns err.
func (p *Prog) endFailed(in *inputs, out *output.Writer, offset uint64, err error, opts options) error {
	if !in.opened || in.ctx.Err() != nil {
		return err
	}
	if werr := p.writeAddress(out, offset, '\n', opts); werr != nil {
		return werr
	}
	return err
}

// dumpStrings writes the NUL terminated strings of at least the number of
// printable characters that -S asks for. A string cut short by -N counts as
// terminated, one ended by the input does not.
func (p *Prog) dumpStrings(r *bufio.Reader, out *output.Writer, opts options) error {
	var run, line []byte
	offset, read := opts.skip, int64(0)
	for {
		c, err := r.ReadByte()
		if err == io.EOF {
			// The string reaches the end of the input: only -N ends it.
			if len(run) > 0 && opts.count >= 0 && read >= opts.count && len(run) >= opts.stringMin {
				_, err := writeString(out, line, offset-uint64(len(run)), run, opts)
				return err
			}
			return nil
		}
		if err != nil {
			return err
		}
		read++
		if isPrintable(c) {
			run = append(run, c)
			offset++
			continue
		}
		if c == 0 && len(run) >= opts.stringMin {
			if line, err = writeString(out, line, offset-uint64(len(run)), run, opts); err != nil {
				return err
			}
		}
		run = run[:0]
		offset++
	}
}

// writeString writes a string of the -S output, formatted in line, which
// it returns for reuse.
func writeString(out *output.Writer, line []byte, offset uint64, s []byte, opts options) ([]byte, error) {
	line = appendAddress(line[:0], offset, ' ', opts)
	line = append(line, s...)
	line = append(line, '\n')
	_, err := out.Write(line)
	return line, err
}

// layout is the output types with the width GNU aligns their fields to, and
// the number of input bytes each output line covers.
type layout struct {
	specs     []spec
	blockSize int
}

// layout returns the layout of the output types of opts. It reports whether
// the widths fit at all.
func (p *Prog) layout(opts options) (layout, bool) {
	lcm := 1
	for _, typ := range opts.types {
		lcm = lcmInt(lcm, typ.size)
	}
	blockSize := max(lcm, 16)
	if opts.width > 0 {
		switch {
		case opts.width%lcm == 0:
			blockSize = opts.width
		default:
			stdopts.Errorf(p.Runtime, "od", "warning: invalid width %d; using %d instead", opts.width, lcm)
			blockSize = lcm
		}
	}
	specs := make([]spec, len(opts.types))
	lineWidth := 0
	for i, typ := range opts.types {
		fields := blockSize / typ.size
		if fields-1 > 0 && fields-1 > math.MaxInt/(fields-1) {
			stdopts.Errorf(p.Runtime, "od", "width %d is too large", opts.width)
			return layout{}, false
		}
		specs[i] = spec{outputType: typ, width: fieldWidth(typ)}
		if w := (specs[i].width + 1) * fields; w > lineWidth {
			lineWidth = w
		}
	}
	for i, sp := range specs {
		specs[i].pad = lineWidth - sp.width*(blockSize/sp.size)
	}
	return layout{specs: specs, blockSize: blockSize}, true
}

func lcmInt(a, b int) int {
	return a / gcdInt(a, b) * b
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

type outputType struct {
	kind   byte // a, c, d, f, o, u or x
	size   int  // the bytes each unit takes from the input
	z      bool // append the column of printable characters
	bfloat bool // a 16-bit bfloat, rather than a half float
}

// spec is an output type with the widths GNU aligns the fields of a line to.
type spec struct {
	outputType
	width int // the columns of a rendered field
	pad   int // the spaces spread over the fields of a line
}

// fieldWidth returns the number of columns a value of typ needs at most,
// as GNU computes it for the alignment of the output.
func fieldWidth(typ outputType) int {
	switch typ.kind {
	case 'a', 'c':
		return 3
	case 'd':
		return (8*typ.size-1)*302/1000 + 2
	case 'o':
		return (8*typ.size + 2) / 3
	case 'u':
		return 8*typ.size*302/1000 + 1
	case 'x':
		return (8*typ.size + 3) / 4
	default: // 'f'
		switch typ.size {
		case 2, 4:
			return 18
		case 8:
			return 36
		default:
			return 42 // the 16-byte long double
		}
	}
}

// padAt returns the spaces a line of fields fields and pad spaces to spread
// over them accumulates before its field i.
func padAt(fields, i, pad int) int {
	return pad/fields*i + pad%fields*i/fields
}

// appendType appends the first nbytes bytes of block as one output line
// of the type sp. The bytes beyond them only pad the units which would
// otherwise be partial, the way zero bytes extend the last input line.
func appendType(dst, block []byte, nbytes int, sp spec, swap bool) []byte {
	fields := len(block) / sp.size
	blank := (len(block) - nbytes) / sp.size
	remaining := sp.pad
	var swapped [16]byte
	for i := fields; blank < i; i-- {
		next := padAt(fields, i-1, sp.pad)
		unit := block[(fields-i)*sp.size : (fields-i+1)*sp.size]
		if swap && sp.size > 1 {
			for k := range unit {
				swapped[k] = unit[len(unit)-1-k]
			}
			unit = swapped[:len(unit)]
		}
		start := len(dst)
		dst = appendUnit(dst, unit, sp.outputType)
		dst = alignRight(dst, start, remaining-next+sp.width)
		remaining = next
	}
	if sp.z {
		dst = appendSpaces(dst, blank*sp.width+padAt(fields, blank, sp.pad))
		dst = append(dst, "  >"...)
		for _, c := range block[:nbytes] {
			if isPrintable(c) {
				dst = append(dst, c)
			} else {
				dst = append(dst, '.')
			}
		}
		dst = append(dst, '<')
	}
	return dst
}

// alignRight pads dst[start:] with leading spaces to width columns.
func alignRight(dst []byte, start, width int) []byte {
	n := len(dst) - start
	if n >= width {
		return dst
	}
	dst = appendSpaces(dst, width-n)
	copy(dst[start+width-n:], dst[start:start+n])
	for k := start; k < start+width-n; k++ {
		dst[k] = ' '
	}
	return dst
}

func appendSpaces(dst []byte, n int) []byte {
	for range n {
		dst = append(dst, ' ')
	}
	return dst
}

// appendUint appends v in base, zero padded to width digits.
func appendUint(dst []byte, v uint64, base, width int) []byte {
	start := len(dst)
	dst = strconv.AppendUint(dst, v, base)
	if n := len(dst) - start; n < width {
		dst = alignRight(dst, start, width)
		for k := start; k < start+width-n; k++ {
			dst[k] = '0'
		}
	}
	return dst
}

func appendUnit(dst, b []byte, typ outputType) []byte {
	switch typ.kind {
	case 'c':
		return appendCharacter(dst, b[0])
	case 'a':
		return append(dst, namedCharacter(b[0]&0x7f)...)
	}
	if typ.size == 16 {
		return append(dst, formatLongDouble(b)...)
	}
	var padded [8]byte
	copy(padded[:], b)
	value := binary.LittleEndian.Uint64(padded[:])
	switch typ.kind {
	case 'o':
		return appendUint(dst, value, 8, fieldWidth(typ))
	case 'x':
		return appendUint(dst, value, 16, fieldWidth(typ))
	case 'u':
		return strconv.AppendUint(dst, value, 10)
	case 'd':
		bits := uint(len(b) * 8)
		if bits < 64 && value&(uint64(1)<<(bits-1)) != 0 {
			value |= ^uint64(0) << bits
		}
		return strconv.AppendInt(dst, int64(value), 10)
	default: // 'f'
		switch len(b) {
		case 2:
			if typ.bfloat {
				return append(dst, formatFloat(float64(math.Float32frombits(uint32(value)<<16)), 32, 6)...)
			}
			return append(dst, formatFloat(halfFloat(uint16(value)), 32, 6)...)
		case 4:
			return append(dst, formatFloat(float64(math.Float32frombits(uint32(value))), 32, 6)...)
		default:
			return append(dst, formatFloat(math.Float64frombits(value), 64, 15)...)
		}
	}
}

// formatFloat renders a float the way GNU od does: with the significant
// digits of the value, never fewer than the precision of its type, in a
// representation that reads back as the same value.
func formatFloat(x float64, bitSize, minPrec int) string {
	switch {
	case math.IsNaN(x):
		return "nan"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	for prec := minPrec; prec <= 20; prec++ {
		s := strconv.FormatFloat(x, 'g', prec, bitSize)
		if back, err := strconv.ParseFloat(s, bitSize); err != nil || back == x {
			return s
		}
	}
	return strconv.FormatFloat(x, 'g', 20, bitSize)
}

// halfFloat decodes an IEEE 754 half precision float.
func halfFloat(u uint16) float64 {
	sign := float64(1)
	if u&0x8000 != 0 {
		sign = -1
	}
	exp := int(u>>10) & 0x1f
	mant := uint64(u & 0x3ff)
	switch exp {
	case 0:
		return sign * math.Ldexp(float64(mant), -24)
	case 0x1f:
		if mant == 0 {
			return sign * math.Inf(1)
		}
		return math.NaN()
	}
	return sign * math.Ldexp(float64(0x400|mant), exp-25)
}

// formatLongDouble renders the x87 80-bit extended precision float of the
// first ten bytes of b, as GNU reads a 16-byte long double, with the
// significant digits of its whole 64-bit significand: the ones a float64
// conversion would round away.
func formatLongDouble(b []byte) string {
	mant := binary.LittleEndian.Uint64(b[:8])
	se := binary.LittleEndian.Uint16(b[8:10])
	sign := ""
	if se&0x8000 != 0 {
		sign = "-"
	}
	switch exp := int(se & 0x7fff); {
	case exp == 0x7fff:
		if mant&^(uint64(1)<<63) == 0 {
			return sign + "inf"
		}
		return "nan"
	case exp == 0 && mant == 0:
		return sign + "0"
	case exp == 0: // a denormal: no integer bit, the exponent at its least
		return sign + formatPrecise(mant, -16445)
	default:
		return sign + formatPrecise(mant, exp-16383-63)
	}
}

// formatPrecise renders mant × 2^exp the way GNU renders a long double:
// with as few significant digits as it takes to read the value back into
// one, and never fewer than the 18 digits a long double is good for.
func formatPrecise(mant uint64, exp int) string {
	f := new(big.Float).SetPrec(64).SetMantExp(
		new(big.Float).SetPrec(64).SetUint64(mant), exp)
	for prec := 18; prec <= 25; prec++ {
		s := f.Text('g', prec)
		back, _, err := big.ParseFloat(s, 10, 64, big.ToNearestEven)
		if err != nil || back.Cmp(f) == 0 {
			return s
		}
	}
	return f.Text('g', 25)
}

// appendAddress appends a file offset as od writes it: in the radix of
// -A, or not at all with -A n, with the pseudo address of --traditional in
// parentheses, and the byte c after it when c is not zero and the address
// is not empty.
func appendAddress(dst []byte, offset uint64, c byte, opts options) []byte {
	if opts.address == 'n' && !opts.labelSet {
		return dst
	}
	base := opts.address
	if base == 'n' {
		base = 'o' // GNU writes the pseudo address alone, in octal
	}
	if opts.address != 'n' {
		dst = appendOffset(dst, offset, opts.address)
	}
	if opts.labelSet {
		if opts.address != 'n' {
			dst = append(dst, ' ')
		}
		dst = append(dst, '(')
		dst = appendOffset(dst, uint64(int64(offset)+opts.pseudoOffset()), base)
		dst = append(dst, ')')
	}
	if c != 0 {
		dst = append(dst, c)
	}
	return dst
}

// pseudoOffset returns the distance from a file offset to the pseudo
// address it is written with.
func (opts options) pseudoOffset() int64 {
	return int64(opts.label) - int64(opts.skip)
}

// writeAddress writes a file offset, with the byte c after it, unless the
// output has no addresses at all.
func (p *Prog) writeAddress(out *output.Writer, offset uint64, c byte, opts options) error {
	if b := appendAddress(nil, offset, c, opts); len(b) > 0 {
		if _, err := out.Write(b); err != nil {
			return err
		}
	}
	return nil
}

func appendOffset(dst []byte, offset uint64, base byte) []byte {
	switch base {
	case 'd':
		return appendUint(dst, offset, 10, 7)
	case 'x':
		return appendUint(dst, offset, 16, 6)
	default:
		return appendUint(dst, offset, 8, 7)
	}
}

func isPrintable(c byte) bool {
	return c >= 0x20 && c <= 0x7e
}

var characterEscapes = [256]string{
	0: "\\0", '\\': "\\\\", '\a': "\\a", '\b': "\\b", '\f': "\\f",
	'\n': "\\n", '\r': "\\r", '\t': "\\t", '\v': "\\v",
}

func appendCharacter(dst []byte, b byte) []byte {
	switch {
	case characterEscapes[b] != "":
		return append(dst, characterEscapes[b]...)
	case isPrintable(b):
		return append(dst, b)
	default:
		return appendUint(dst, uint64(b), 8, 3)
	}
}

var characterNames = [...]string{
	"nul", "soh", "stx", "etx", "eot", "enq", "ack", "bel",
	"bs", "ht", "nl", "vt", "ff", "cr", "so", "si",
	"dle", "dc1", "dc2", "dc3", "dc4", "nak", "syn", "etb",
	"can", "em", "sub", "esc", "fs", "gs", "rs", "us",
	"sp",
}

func namedCharacter(b byte) string {
	if b <= 32 {
		return characterNames[b]
	}
	if b == 127 {
		return "del"
	}
	return string(b)
}

var _ coreutils.Program = (*Prog)(nil)
