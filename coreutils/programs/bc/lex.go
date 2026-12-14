package bc

import (
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
)

// readChunk is how much source the lexer asks of its input at a time.
const readChunk = 32 << 10

// tokenKind enumerates the lexical tokens of the bc language.
type tokenKind int

const (
	tokEOF tokenKind = iota
	tokNewline
	tokNumber
	tokString
	tokLetter
	tokAssign
	tokRel
	tokMul
	tokIncrDecr
	tokKeyword
	tokPunct
	tokBad
)

// keyword enumerates the reserved words: the POSIX ones plus the GNU
// extensions this implementation supports.
type keyword int

const (
	kwNone keyword = iota
	kwAuto
	kwBreak
	kwContinue
	kwDefine
	kwElse
	kwFor
	kwHalt
	kwIbase
	kwIf
	kwLength
	kwLimits
	kwObase
	kwPrint
	kwQuit
	kwReturn
	kwScale
	kwSqrt
	kwWhile
)

var keywordText = map[string]keyword{
	"auto":     kwAuto,
	"break":    kwBreak,
	"continue": kwContinue,
	"define":   kwDefine,
	"else":     kwElse,
	"for":      kwFor,
	"halt":     kwHalt,
	"ibase":    kwIbase,
	"if":       kwIf,
	"length":   kwLength,
	"limits":   kwLimits,
	"obase":    kwObase,
	"print":    kwPrint,
	"quit":     kwQuit,
	"return":   kwReturn,
	"scale":    kwScale,
	"sqrt":     kwSqrt,
	"while":    kwWhile,
}

var registerNames = map[keyword]register{
	kwScale: regScale,
	kwIbase: regIbase,
	kwObase: regObase,
}

// register identifies one of the three internal registers.
type register int

const (
	regScale register = iota
	regIbase
	regObase
)

// token is one lexical token, with the line it starts on.
type token struct {
	kind tokenKind
	text string
	kw   keyword
	ch   byte
	num  numLit
	line int
}

func (t token) sign(ch byte) bool {
	return t.kind == tokPunct && t.ch == ch
}

func (t token) isKeyword(kw keyword) bool {
	return t.kind == tokKeyword && t.kw == kw
}

func (t token) reg() (register, bool) {
	r, ok := registerNames[t.kw]
	return r, ok && t.kind == tokKeyword
}

// show describes the token in a diagnostic.
func (t token) show() string {
	switch t.kind {
	case tokEOF:
		return "end of input"
	case tokNewline:
		return "newline"
	case tokBad:
		return t.text
	case tokNumber:
		return "number '" + t.text + "'"
	case tokString:
		return "string"
	default:
		return quoteText(t.text)
	}
}

// quoteText quotes a token for a diagnostic, escaping the bytes which would
// otherwise drop a control character into the message.
func quoteText(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c > 0x7e {
			b.WriteString("\\x")
			b.WriteString(hexDigit(c >> 4))
			b.WriteString(hexDigit(c & 0xf))
			continue
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('\'')
	return b.String()
}

func hexDigit(n byte) string {
	return strconv.FormatUint(uint64(n), 16)
}

// lexer turns the source of one input into tokens, reading it as the tokens
// are needed so that a program runs as it arrives rather than after it ends.
type lexer struct {
	ctx  context.Context
	r    io.Reader
	src  []byte
	pos  int
	line int
	eof  bool
	err  error
	stop string
	bad  int
	step int
}

func newLexer(ctx context.Context, r io.Reader) *lexer {
	return &lexer{ctx: ctx, r: r, line: 1}
}

// fill reads more of the input until the byte at offset i past the current
// position is there, reporting whether it is. It stops at the end of the line
// which is already buffered, so that an interactive input is answered as each
// line arrives instead of after the next one is typed.
func (l *lexer) fill(i int) bool {
	for l.pos+i >= len(l.src) {
		if l.eof || l.err != nil {
			return false
		}
		if idx := bytes.IndexByte(l.src[l.pos:], '\n'); idx >= 0 && i <= idx+1 {
			return false
		}
		l.read()
	}
	return true
}

// buffered reports whether the text already read holds a whole line after the
// position the lexer stands at, so that a token can be read from it without
// waiting for more input.
func (l *lexer) buffered() bool {
	return l.eof || l.err != nil || bytes.IndexByte(l.src[l.pos:], '\n') >= 0
}

// read takes the next chunk of the input, ending the lexing on its failure.
func (l *lexer) read() {
	buf := make([]byte, readChunk)
	n, err := l.r.Read(buf)
	if n > 0 {
		l.src = append(l.src, buf[:n]...)
	}
	switch {
	case err == io.EOF:
		l.eof = true
	case err != nil:
		l.err = err
	case n == 0:
		// A reader handing back nothing would keep the loop spinning.
		l.eof = true
	}
}

// next returns the next token of the input.
func (l *lexer) next() token {
	l.step++
	if l.step%ctxEvery == 0 {
		l.check()
	}
	if !l.skipSpace() {
		if l.stop != "" {
			t := badToken(l.bad, l.stop)
			l.stop = ""
			return t
		}
		return token{kind: tokEOF, text: "end of input", line: l.line}
	}
	line := l.line
	c := l.src[l.pos]
	switch {
	case c == '\n':
		l.pos++
		l.line++
		return token{kind: tokNewline, text: "newline", line: line}
	case c == '"':
		return l.lexString(line)
	case isDigitByte(c) || c == '.':
		return l.lexNumber(line)
	case isLetterByte(c):
		return l.lexName(line)
	}
	l.pos++
	return l.lexOperator(line, c)
}

// mark returns where the lexer stands, and rewind puts it back there. The
// two let the parser look ahead without losing what was already read.
func (l *lexer) mark() lexMark {
	return lexMark{pos: l.pos, line: l.line, stop: l.stop, bad: l.bad}
}

type lexMark struct {
	pos  int
	line int
	stop string
	bad  int
}

func (l *lexer) rewind(m lexMark) {
	l.pos, l.line, l.stop, l.bad = m.pos, m.line, m.stop, m.bad
}

// check ends the lexing when the context is done.
func (l *lexer) check() {
	if l.err != nil {
		return
	}
	if err := l.ctx.Err(); err != nil {
		l.err = err
		l.eof = true
	}
}

// skipSpace advances past the blanks, the comments and the line
// continuations, reporting whether a token starts at the new position. It
// stops at an unterminated comment, leaving its message in l.stop.
func (l *lexer) skipSpace() bool {
	for l.fill(0) {
		switch c := l.src[l.pos]; {
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.pos++
		case c == '\\' && l.fill(1) && l.src[l.pos+1] == '\n':
			l.pos += 2
			l.line++
		case c == '/' && l.fill(1) && l.src[l.pos+1] == '*':
			if !l.skipComment() {
				return false
			}
		default:
			return true
		}
	}
	return false
}

func (l *lexer) skipComment() bool {
	line := l.line
	l.pos += 2
	start := l.pos
	for l.fill(0) {
		if (l.pos-start)%ctxEvery == 0 {
			l.check()
			if l.err != nil {
				return false
			}
		}
		if l.src[l.pos] == '*' && l.fill(1) && l.src[l.pos+1] == '/' {
			l.pos += 2
			return true
		}
		if l.src[l.pos] == '\n' {
			l.line++
		}
		l.pos++
	}
	l.stop = "unterminated comment"
	l.bad = line
	return false
}

// lexString reads a string constant, which ends at the next double quote and
// takes every other character literally.
func (l *lexer) lexString(line int) token {
	l.pos++
	var b strings.Builder
	for l.fill(0) {
		if b.Len()%ctxEvery == 0 {
			l.check()
			if l.err != nil {
				return token{kind: tokEOF, text: "end of input", line: line}
			}
		}
		switch c := l.src[l.pos]; {
		case c == '"':
			l.pos++
			return token{kind: tokString, text: b.String(), line: line}
		case c == '\\' && l.fill(1) && l.src[l.pos+1] == '\n':
			b.WriteString("\\\n")
			l.pos += 2
			l.line++
		case c == '\n':
			b.WriteByte(c)
			l.pos++
			l.line++
		default:
			b.WriteByte(c)
			l.pos++
		}
		if b.Len() > maxString {
			return badToken(line, "string longer than the BC_STRING_MAX of "+strconv.Itoa(maxString))
		}
	}
	return badToken(line, "unterminated string")
}

// lexNumber reads a numeric constant: a run of digits holding at most one
// radix point.
func (l *lexer) lexNumber(line int) token {
	var b strings.Builder
	digits, points := 0, 0
	for l.fill(0) {
		if digits%ctxEvery == 0 {
			l.check()
			if l.err != nil {
				return token{kind: tokEOF, text: "end of input", line: line}
			}
		}
		switch c := l.src[l.pos]; {
		case isDigitByte(c):
			digits++
			if digits > maxNumberText {
				l.pos++
				return badToken(line, "number literal longer than "+strconv.Itoa(maxNumberText)+" digits")
			}
			b.WriteByte(c)
			l.pos++
		case c == '.':
			if points > 0 {
				l.pos++
				return badToken(line, "invalid number: "+b.String()+string(c))
			}
			points++
			b.WriteByte(c)
			l.pos++
		case c == '\\' && l.fill(1) && l.src[l.pos+1] == '\n':
			l.pos += 2
			l.line++
		default:
			return l.finishNumber(line, b.String(), digits, points)
		}
	}
	return l.finishNumber(line, b.String(), digits, points)
}

func (l *lexer) finishNumber(line int, text string, digits, points int) token {
	if digits == 0 || points > 1 {
		return badToken(line, "invalid number: "+text)
	}
	integer, frac, _ := strings.Cut(text, ".")
	return token{kind: tokNumber, text: text, line: line, num: numLit{integer: integer, frac: frac}}
}

// lexName reads a keyword, or the single letter of a variable, an array or a
// function name.
func (l *lexer) lexName(line int) token {
	end := l.pos
	for l.fill(end-l.pos+1) && isLetterByte(l.src[end]) {
		end++
	}
	if word := string(l.src[l.pos:end]); end-l.pos > 1 {
		if kw, ok := keywordText[word]; ok {
			l.pos = end
			return token{kind: tokKeyword, text: word, kw: kw, line: line}
		}
	}
	text := string(l.src[l.pos])
	l.pos++
	return token{kind: tokLetter, text: text, line: line}
}

// lexOperator reads the operators and the single-character delimiters,
// taking the longest token it can.
func (l *lexer) lexOperator(line int, c byte) token {
	n := byte(0)
	if l.fill(1) {
		n = l.src[l.pos]
	}
	switch c {
	case '+', '-', '*', '/', '%', '^':
		if (c == '+' && n == '+') || (c == '-' && n == '-') {
			l.pos++
			return token{kind: tokIncrDecr, text: string([]byte{c, n}), ch: c, line: line}
		}
		if n == '=' {
			l.pos++
			return token{kind: tokAssign, text: string([]byte{c, n}), ch: c, line: line}
		}
		kind := tokPunct
		if c == '*' || c == '/' || c == '%' {
			kind = tokMul
		}
		return token{kind: kind, text: string(c), ch: c, line: line}
	case '=':
		if n == '=' {
			l.pos++
			return token{kind: tokRel, text: "==", ch: '=', line: line}
		}
		return token{kind: tokAssign, text: "=", ch: '=', line: line}
	case '<', '>':
		if n == '=' {
			l.pos++
			return token{kind: tokRel, text: string([]byte{c, '='}), ch: c, line: line}
		}
		return token{kind: tokRel, text: string(c), ch: c, line: line}
	case '!':
		if n == '=' {
			l.pos++
			return token{kind: tokRel, text: "!=", ch: '!', line: line}
		}
		return badToken(line, "invalid character: "+quoteText(string(c)))
	}
	if strings.IndexByte("(),;[]{}", c) >= 0 {
		return token{kind: tokPunct, text: string(c), ch: c, line: line}
	}
	return badToken(line, "invalid character: "+quoteText(string(c)))
}

func badToken(line int, msg string) token {
	return token{kind: tokBad, text: msg, line: line}
}

func isDigitByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'F'
}

func isLetterByte(c byte) bool {
	return c >= 'a' && c <= 'z'
}
