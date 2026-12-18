// Package basex implements the behavior shared by the base32 and base64
// utilities, on top of the RFC 4648 encodings of the standard library.
package basex

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// ErrInvalidInput reports input that can't be decoded.
var ErrInvalidInput = errors.New("invalid input")

// padChar is the padding character of both codecs, like the standard library
// encodings use.
const padChar = '='

// defaultWrap is how many characters an encoded line holds, like GNU does.
const defaultWrap = 76

// chunkSize is how many bytes or characters are processed at a time. It's a
// multiple of every group size, so padding only ever shows up at the end of
// the encoded output.
const chunkSize = 1024 * 3 * 10

// Base32 is the codec used by the base32 utility.
var Base32 = Codec{
	Name:        "base32",
	enc:         base32.StdEncoding,
	dec:         base32.StdEncoding,
	alphabet:    "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567",
	block:       5,
	group:       8,
	charBits:    5,
	shortGroups: false,
	batchDecode: decode32Batch,
}

// Base64 is the codec used by the base64 utility.
var Base64 = Codec{
	Name:        "base64",
	enc:         base64.StdEncoding,
	dec:         base64.StdEncoding,
	alphabet:    "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/",
	block:       3,
	group:       4,
	charBits:    6,
	shortGroups: true,
}

// Codec encodes and decodes like the base32 and base64 utilities do.
type Codec struct {
	// Name is the program name, used on diagnostic messages.
	Name string

	enc, dec encoding
	alphabet string
	block    int
	group    int

	// charBits is how many bits each character carries.
	charBits int

	// shortGroups reports whether a padded group shorter than group is
	// decoded before failing, as GNU base64 does and base32 doesn't.
	shortGroups bool

	// batchDecode decodes whole unpadded groups when set.
	batchDecode func(dst, src []byte) bool
}

// encoding is the API shared by the base32 and base64 encodings of the
// standard library.
type encoding interface {
	Encode(dst, src []byte)
	Decode(dst, src []byte) (int, error)
	EncodedLen(n int) int
	DecodedLen(n int) int
}

// Run encodes or decodes the input given by args and writes the result to the
// standard output. The standard input is used when no operand is given, and
// also when the operand is "-".
//
// Reading is interrupted when ctx is done, and the context error is returned.
func (c *Codec) Run(ctx context.Context, rt *coreutils.Runtime, args []string) error {
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(rt, c.Name, err)
	}
	if len(operands) > 1 {
		stdopts.Errorf(rt, c.Name, "extra operand '%s'", operands[1])
		stdopts.TryHelp(rt, c.Name)
		return &coreutils.ExitError{Code: 2}
	}

	in := input.Input{Stdin: true}
	if len(operands) == 1 {
		in = input.New(operands[0])
	}
	if !in.Stdin && in.Name == "" {
		stdopts.Errorf(rt, c.Name, "invalid zero-length file name")
		return &coreutils.ExitError{Code: 1}
	}

	r, err := input.Open(rt, ctx, in)
	if err != nil {
		stdopts.Errorf(rt, c.Name, "%s: %v", in.Label(), patherr.Unwrap(err))
		return &coreutils.ExitError{Code: 1, Err: err}
	}
	defer r.Close()

	w := output.Stdout(rt, c.Name)
	if opts.decode {
		err = c.Decode(ctx, w, r, opts.ignoreGarbage)
	} else {
		err = c.Encode(ctx, w, r, opts.wrap)
	}
	switch {
	case err == nil, errors.As(err, new(*output.WriteError)):
	case ctx.Err() != nil:
		err = ctx.Err()
	case errors.Is(err, ErrInvalidInput):
		w.Errorf("invalid input")
		err = &coreutils.ExitError{Code: 1}
	default:
		w.Errorf("%s: %v", in.Label(), patherr.Unwrap(err))
		err = &coreutils.ExitError{Code: 1, Err: err}
	}
	return w.Finish(1, err)
}

// Encode writes the base-N encoding of r to w, breaking it into lines of wrap
// characters when wrap is greater than zero. Reading is interrupted when ctx
// is done.
func (c *Codec) Encode(ctx context.Context, w io.Writer, r io.Reader, wrap int) error {
	line := liner{w: w, wrap: wrap}
	src := make([]byte, chunkSize)
	dst := make([]byte, c.enc.EncodedLen(chunkSize))

	// carry holds the bytes of a group that isn't complete yet.
	carry := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(src[carry:])
		total := carry + n
		full := total / c.block * c.block

		if full > 0 {
			enc := dst[:c.enc.EncodedLen(full)]
			c.enc.Encode(enc, src[:full])
			if werr := line.write(enc); werr != nil {
				return werr
			}
		}
		carry = copy(src, src[full:total])

		if err != nil {
			if !errors.Is(err, io.EOF) {
				return err
			}
			if carry > 0 {
				enc := dst[:c.enc.EncodedLen(carry)]
				c.enc.Encode(enc, src[:carry])
				if werr := line.write(enc); werr != nil {
					return werr
				}
			}
			return line.finish()
		}
	}
}

// Decode writes the decoded bytes of r to w. <newline> characters are always
// ignored, and other characters outside of the alphabet are ignored when
// ignoreGarbage is true, making the input invalid otherwise. Reading is
// interrupted when ctx is done.
func (c *Codec) Decode(ctx context.Context, w io.Writer, r io.Reader, ignoreGarbage bool) error {
	src := make([]byte, chunkSize)
	dst := make([]byte, c.dec.DecodedLen(chunkSize+c.group))
	var pending []byte

	var valid [256]bool
	valid[padChar] = true
	for i := range len(c.alphabet) {
		valid[c.alphabet[i]] = true
	}

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := r.Read(src)
		if ignoreGarbage {
			for _, b := range src[:n] {
				if b != '\n' && valid[b] {
					pending = append(pending, b)
				}
			}
		} else {
			for chunk := src[:n]; len(chunk) > 0; {
				run := chunk
				if i := bytes.IndexByte(chunk, '\n'); i >= 0 {
					run = chunk[:i]
					chunk = chunk[i+1:]
				} else {
					chunk = nil
				}
				start := 0
				for i, b := range run {
					if !valid[b] {
						pending = append(pending, run[start:i+1]...)
						var derr error
						if pending, derr = c.decodeGroups(w, pending, dst); derr != nil {
							return derr
						}
						if derr = c.decodeLast(w, pending, dst); derr != nil {
							return derr
						}
						return ErrInvalidInput
					}
				}
				pending = append(pending, run...)
			}
		}

		var derr error
		if pending, derr = c.decodeGroups(w, pending, dst); derr != nil {
			return derr
		}
		if err == nil {
			continue
		}
		if !errors.Is(err, io.EOF) {
			return err
		}
		return c.decodeLast(w, pending, dst)
	}
}

// decodeGroups decodes every complete group of src and returns whatever is
// still pending. A group holding padding is decoded on its own, since the
// standard library only accepts it at the end of the input, while GNU decodes
// one group at a time and thus accepts it anywhere.
func (c *Codec) decodeGroups(w io.Writer, src, dst []byte) ([]byte, error) {
	for len(src) >= c.group {
		n := len(src) / c.group * c.group
		if p := bytes.IndexByte(src, padChar); p >= 0 {
			if g := p / c.group; g == 0 {
				n = c.group
			} else {
				n = g * c.group
			}
		}
		if err := c.decode(w, src[:n], dst); err != nil {
			if errors.Is(err, ErrInvalidInput) {
				err = c.decodePartial(w, src[:n], dst)
			}
			return src[n:], err
		}
		src = src[n:]
	}
	return src, nil
}

// decodeLast decodes the pending input left at the end of the stream, padding
// it first when it comes without padding, like GNU does.
func (c *Codec) decodeLast(w io.Writer, pending, dst []byte) error {
	if len(pending) == 0 {
		return nil
	}
	if pending[len(pending)-1] != padChar {
		pending = append(pending, bytes.Repeat([]byte{padChar}, c.group-len(pending))...)
	}
	return c.decodePartial(w, pending, dst)
}

// decodePartial decodes src group by group, writing the bytes it can complete
// before returning ErrInvalidInput, as GNU does.
func (c *Codec) decodePartial(w io.Writer, src, dst []byte) error {
	for len(src) > 0 {
		n := min(c.group, len(src))
		got, ok := c.decodeGroup(src[:n], dst)
		if got > 0 {
			if _, err := w.Write(dst[:got]); err != nil {
				return err
			}
		}
		if !ok {
			return ErrInvalidInput
		}
		src = src[n:]
	}
	return nil
}

// decodeGroup decodes one group from src, returning the bytes it could
// complete and whether the group was valid.
func (c *Codec) decodeGroup(src, dst []byte) (int, bool) {
	if len(src) < c.group && !c.shortGroups {
		return 0, false
	}
	var acc, bits uint32
	n := 0
	for i, b := range src {
		if b == padChar {
			if len(src) != c.group || i < 2 || int(bits) >= c.charBits || acc != 0 {
				return n, false
			}
			for _, rest := range src[i:] {
				if rest != padChar {
					return n, false
				}
			}
			return n, true
		}
		v := strings.IndexByte(c.alphabet, b)
		if v < 0 {
			return n, false
		}
		acc = acc<<c.charBits | uint32(v)
		bits += uint32(c.charBits)
		if bits >= 8 {
			bits -= 8
			dst[n] = byte(acc >> bits)
			n++
			acc &= 1<<bits - 1
		}
	}
	return n, len(src) == c.group && bits == 0
}

// decode decodes a whole number of groups from src, writing them to w.
func (c *Codec) decode(w io.Writer, src, dst []byte) error {
	if c.batchDecode != nil && len(src)%c.group == 0 && bytes.IndexByte(src, padChar) < 0 {
		n := len(src) / c.group * c.block
		if c.batchDecode(dst[:n], src) {
			_, err := w.Write(dst[:n])
			return err
		}
	}
	n, err := c.dec.Decode(dst[:c.dec.DecodedLen(len(src))], src)
	if err != nil {
		return ErrInvalidInput
	}
	if err := c.checkCanonical(dst[:n], src); err != nil {
		return err
	}
	_, err = w.Write(dst[:n])
	return err
}

const (
	byteHigh = 0x8080808080808080
	byteOnes = 0x0101010101010101
)

// byteRange sets the high bit of each byte of x in [lo, hi].
func byteRange(x uint64, lo, hi byte) uint64 {
	ge := func(n byte) uint64 {
		return ((x | byteHigh) - uint64(n)*byteOnes) & byteHigh
	}
	return ge(lo) &^ ge(hi+1)
}

// byteMask expands the high bits of m to full byte masks.
func byteMask(m uint64) uint64 {
	return (m >> 7) * 0xff
}

// decode32Batch decodes whole base32 groups without padding eight characters
// at a time using 64-bit SWAR.
func decode32Batch(dst, src []byte) bool {
	if len(src) == 0 || len(src)%8 != 0 {
		return false
	}
	for len(src) >= 8 {
		w := binary.LittleEndian.Uint64(src)
		if w&byteHigh != 0 {
			return false
		}
		upper := byteRange(w, 'A', 'Z')
		digit := byteRange(w, '2', '7')
		if upper|digit != byteHigh {
			return false
		}
		um, dm := byteMask(upper), byteMask(digit)
		v := (w&um - (um & (uint64('A') * byteOnes))) | (w&dm - (dm & (24 * byteOnes)))
		m0, m1, m2, m3 := byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
		m4, m5, m6, m7 := byte(v>>32), byte(v>>40), byte(v>>48), byte(v>>56)
		dst[0] = m0<<3 | m1>>2
		dst[1] = m1<<6 | m2<<1 | m3>>4
		dst[2] = m3<<4 | m4>>1
		dst[3] = m4<<7 | m5<<2 | m6>>3
		dst[4] = m6<<5 | m7
		src, dst = src[8:], dst[5:]
	}
	return true
}

// checkCanonical rejects an encoding that doesn't come back when the decoded
// bytes are encoded again, which is how GNU discards input with an unused
// padding length or with non-zero trailing bits.
func (c *Codec) checkCanonical(decoded, src []byte) error {
	if bytes.IndexByte(src, padChar) < 0 {
		return nil
	}
	enc := make([]byte, c.enc.EncodedLen(len(decoded)))
	c.enc.Encode(enc, decoded)
	if !bytes.Equal(enc, src) {
		return ErrInvalidInput
	}
	return nil
}

// options holds what the -d, -i and -w options select.
type options struct {
	decode        bool
	ignoreGarbage bool
	wrap          int
}

// longOptions maps the long options of the utility to the short ones they
// stand for.
var longOptions = map[string]rune{
	"decode":         'd',
	"ignore-garbage": 'i',
	"wrap":           'w',
}

// parseFlags parses the options and operands. The -w option takes a number
// option-argument, either attached or in the next argument, and the last one
// given wins. Option parsing stops at the first operand or at "--".
func parseFlags(args []string) (options, []string, error) {
	opts := options{wrap: defaultWrap}
	operands, err := getopt.Set{Valued: "w", Long: longOptions}.Parse(args, func(opt rune, value string) error {
		switch opt {
		case 'd':
			opts.decode = true
		case 'i':
			opts.ignoreGarbage = true
		case 'w':
			wrap, err := parseWrap(value)
			if err != nil {
				return err
			}
			opts.wrap = wrap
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

// parseWrap parses the number option-argument of -w: a non-negative amount of
// columns, where zero disables line wrapping. Leading ASCII whitespace is
// ignored, and a value too big for an int disables wrapping as well, like GNU
// does.
func parseWrap(value string) (int, error) {
	digits := strings.TrimLeft(value, " \t\n\v\f\r")
	wrap, err := strconv.ParseInt(digits, 10, 0)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) && wrap > 0 {
			return 0, nil
		}
		return 0, fmt.Errorf("invalid wrap size: '%s'", value)
	}
	if wrap < 0 {
		return 0, fmt.Errorf("invalid wrap size: '%s'", value)
	}
	return int(wrap), nil
}

// liner writes the encoded output, breaking it into lines of a given amount
// of characters.
type liner struct {
	w    io.Writer
	wrap int
	col  int
}

// write writes p, breaking the lines where the wrapping column asks for it.
func (l *liner) write(p []byte) error {
	if l.wrap == 0 {
		_, err := l.w.Write(p)
		return err
	}
	for len(p) > 0 {
		if l.col == l.wrap {
			if _, err := io.WriteString(l.w, "\n"); err != nil {
				return err
			}
			l.col = 0
		}
		n := min(l.wrap-l.col, len(p))
		if _, err := l.w.Write(p[:n]); err != nil {
			return err
		}
		l.col += n
		p = p[n:]
	}
	return nil
}

// finish terminates the last line, which only happens when wrapping is on.
func (l *liner) finish() error {
	if l.wrap == 0 || l.col == 0 {
		return nil
	}
	l.col = 0
	_, err := io.WriteString(l.w, "\n")
	return err
}
