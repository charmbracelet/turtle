package xargs

import (
	"bufio"
	"errors"
	"io"
)

// splitMode is how the input is split into items.
type splitMode int

const (
	splitBlanks  splitMode = iota // blanks and newlines, with quotes and escapes
	splitLines                    // -I: unescaped newlines
	splitLogical                  // -L: newlines, continued after trailing blanks
	splitNull                     // -0: null bytes, dropping trailing bytes
	splitDelim                    // -d: the delimiter byte
)

// tokenizer reads the input items one at a time, so the invocations can run
// as the input arrives.
type tokenizer struct {
	r     *bufio.Reader
	mode  splitMode
	delim byte
	eof   string // logical end-of-file string, "" when disabled
	buf   []byte
	err   error // sticky, so nothing is read past the end of the input
}

// newTokenizer returns a tokenizer splitting r as the options require. The
// -0 and -d options disable the logical end-of-file string.
func newTokenizer(r io.Reader, opts options) *tokenizer {
	t := &tokenizer{r: bufio.NewReaderSize(r, 64<<10), eof: opts.eof}
	switch {
	case opts.delimSet:
		t.mode, t.delim, t.eof = splitDelim, opts.delim, ""
	case opts.zero:
		t.mode, t.eof = splitNull, ""
	case opts.replstr != "":
		t.mode = splitLines
	case opts.maxLines > 0:
		t.mode = splitLogical
	}
	return t
}

// Next returns the next item, or io.EOF at the end of the input or at the
// logical end-of-file string. The item is only valid until the next call.
func (t *tokenizer) Next() ([]byte, error) {
	var (
		item []byte
		err  error
	)
	switch t.mode {
	case splitBlanks:
		item, err = t.blankItem()
	case splitLines:
		item, err = t.line()
	case splitLogical:
		item, err = t.logicalLine()
	case splitNull:
		item, err = t.delimited(0, false)
	case splitDelim:
		item, err = t.delimited(t.delim, true)
	}
	if err != nil {
		return nil, err
	}
	if t.eof != "" && string(item) == t.eof {
		t.err = io.EOF
		return nil, io.EOF
	}
	return item, nil
}

func (t *tokenizer) readByte() (byte, error) {
	if t.err != nil {
		return 0, t.err
	}
	c, err := t.r.ReadByte()
	t.err = err
	return c, err
}

// readUntil appends the bytes up to the next delim to t.buf, without it,
// reporting whether it was found.
func (t *tokenizer) readUntil(delim byte) (bool, error) {
	for t.err == nil {
		chunk, err := t.r.ReadSlice(delim)
		t.buf = append(t.buf, chunk...)
		switch {
		case err == nil:
			t.buf = t.buf[:len(t.buf)-1]
			return true, nil
		case !errors.Is(err, bufio.ErrBufferFull):
			t.err = err
		}
	}
	return false, t.err
}

// blankItem reads an item delimited by unquoted and unescaped blanks and
// newlines. Double quotes and apostrophes quote the characters they enclose
// up to a newline, a backslash escapes any character, and adjacent
// delimiters are a single one.
func (t *tokenizer) blankItem() ([]byte, error) {
	t.buf = t.buf[:0]
	var (
		started bool
		quote   byte
	)
	for {
		c, err := t.readByte()
		if err != nil {
			if errors.Is(err, io.EOF) && started {
				return t.buf, nil
			}
			return nil, err
		}
		switch {
		case quote != 0:
			switch c {
			case '\n': // a <newline> can't be quoted: it ends the item
				return t.buf, nil
			case quote:
				quote = 0
			default:
				t.buf = append(t.buf, c)
			}
		case c == '"' || c == '\'':
			quote, started = c, true
		case c == '\\':
			started = true
			next, err := t.readByte()
			switch {
			case err == nil:
				t.buf = append(t.buf, next)
			case errors.Is(err, io.EOF):
				t.buf = append(t.buf, '\\')
			default:
				return nil, err
			}
		case c == ' ' || c == '\t' || c == '\n':
			if started {
				return t.buf, nil
			}
		default:
			started = true
			t.buf = append(t.buf, c)
		}
	}
}

// line reads an item for the -I option: a line delimited by a newline not
// escaped by a backslash, without its leading blanks. Blank lines are
// skipped.
func (t *tokenizer) line() ([]byte, error) {
	for {
		t.buf = t.buf[:0]
		for {
			found, err := t.readUntil('\n')
			if err != nil && !errors.Is(err, io.EOF) {
				return nil, err
			}
			if !found || !escaped(t.buf, len(t.buf)) {
				break
			}
			t.buf = append(t.buf, '\n')
		}
		start := 0
		for start < len(t.buf) && isBlank(t.buf[start]) {
			start++
		}
		if start < len(t.buf) {
			return t.buf[start:], nil
		}
		if t.err != nil {
			return nil, t.err
		}
	}
}

// logicalLine reads an item for the -L option: a non-empty line, which
// continues on the next non-empty line when it ends in unescaped blanks,
// dropping those blanks and the newlines in between.
func (t *tokenizer) logicalLine() ([]byte, error) {
	for {
		t.buf = t.buf[:0]
		if err := t.appendLine(); err != nil {
			return nil, err
		}
		for {
			end := trimTrailingBlanks(t.buf)
			if end == len(t.buf) {
				break
			}
			t.buf = t.buf[:end]
			if err := t.appendLine(); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, err
			}
		}
		if len(t.buf) > 0 {
			return t.buf, nil
		}
	}
}

// appendLine appends the next non-empty line to t.buf.
func (t *tokenizer) appendLine() error {
	for {
		n := len(t.buf)
		found, err := t.readUntil('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(t.buf) > n {
			return nil
		}
		if !found {
			return io.EOF
		}
	}
}

// delimited reads an item terminated by delim. A final run of bytes without
// it is an item too when keepLast is set, and dropped otherwise, as it can
// signal incomplete data.
func (t *tokenizer) delimited(delim byte, keepLast bool) ([]byte, error) {
	t.buf = t.buf[:0]
	found, err := t.readUntil(delim)
	switch {
	case found:
		return t.buf, nil
	case errors.Is(err, io.EOF) && keepLast && len(t.buf) > 0:
		return t.buf, nil
	default:
		return nil, err
	}
}

// trimTrailingBlanks returns the length of line without its trailing
// unescaped blanks.
func trimTrailingBlanks(line []byte) int {
	end := len(line)
	for end > 0 && isBlank(line[end-1]) && !escaped(line, end-1) {
		end--
	}
	return end
}

// escaped reports whether the byte at position i is preceded by an odd
// number of backslashes.
func escaped(data []byte, i int) bool {
	n := 0
	for j := i - 1; j >= 0 && data[j] == '\\'; j-- {
		n++
	}
	return n%2 == 1
}

func isBlank(c byte) bool {
	return c == ' ' || c == '\t'
}
