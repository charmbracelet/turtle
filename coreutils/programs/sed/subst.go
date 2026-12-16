package sed

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// substitute applies an s command to the pattern space.
func (r *runner) substitute(s *subst) error {
	matches := s.re.FindAllSubmatchIndex(r.pattern, -1)
	if len(matches) == 0 {
		return nil
	}
	var use [][]int
	switch {
	case s.nth > 0 && s.global: // every match from the nth one on
		if s.nth <= len(matches) {
			use = matches[s.nth-1:]
		}
	case s.nth > 0:
		if s.nth <= len(matches) {
			use = [][]int{matches[s.nth-1]}
		}
	case s.global:
		use = matches
	default:
		use = matches[:1]
	}

	b := r.scratch[:0]
	pos := 0
	for _, m := range use {
		b = append(b, r.pattern[pos:m[0]]...)
		b = expand(b, s.tmpl, r.pattern, m)
		pos = m[1]
	}
	b = append(b, r.pattern[pos:]...)
	r.pattern, r.scratch = b, r.pattern
	r.substituted = true

	if s.print {
		if err := r.writeLine(r.pattern); err != nil {
			return err
		}
	}
	if s.file != "" {
		if err := r.writeTo(s.file, r.pattern, r.hasTerm); err != nil {
			return err
		}
	}
	return nil
}

// expand appends the replacement of a substitution for the match m to b.
func expand(b []byte, tmpl []replItem, line []byte, m []int) []byte {
	var c caser
	for _, item := range tmpl {
		switch {
		case item.caseOp != 0:
			c.set(item.caseOp)
		case item.group >= 0:
			if lo := 2 * item.group; lo+1 < len(m) && m[lo] >= 0 {
				b = caseAppend(&c, b, line[m[lo]:m[lo+1]])
			}
		case item.group == -1:
			b = caseAppend(&c, b, line[m[0]:m[1]])
		default:
			b = caseAppend(&c, b, item.literal)
		}
	}
	return b
}

// caser applies the \u \l \U \L \E escapes of a replacement to the text the
// replacement writes, be it literal or taken from the match.
type caser struct {
	upper, lower, nextUpper, nextLower bool
}

func (c *caser) set(op byte) {
	switch op {
	case 'U':
		c.upper, c.lower = true, false
	case 'L':
		c.lower, c.upper = true, false
	case 'E':
		*c = caser{}
	case 'u':
		c.nextUpper = true
	case 'l':
		c.nextLower = true
	}
}

// caseAppend appends text to b, converted by the escapes of c.
func caseAppend[T string | []byte](c *caser, b []byte, text T) []byte {
	if len(text) == 0 {
		return b
	}
	if !c.upper && !c.lower && !c.nextUpper && !c.nextLower {
		return append(b, text...)
	}
	s := string(text)
	// The \u and \l escapes take the next character after the running
	// conversion, which then goes on with the rest of the text.
	switch {
	case c.upper:
		s = strings.ToUpper(s)
	case c.lower:
		s = strings.ToLower(s)
	}
	if c.nextUpper || c.nextLower {
		r, size := utf8.DecodeRuneInString(s)
		if c.nextUpper {
			r = unicode.ToUpper(r)
		} else {
			r = unicode.ToLower(r)
		}
		c.nextUpper, c.nextLower = false, false
		s = string(r) + s[size:]
	}
	return append(b, s...)
}

// transliterate replaces the characters of a y command found in s by their
// counterparts, keeping the ones that aren't in its string1, and appends the
// result to b.
func transliterate(b []byte, m map[rune]rune, s []byte) []byte {
	for _, r := range string(s) {
		if to, ok := m[r]; ok {
			r = to
		}
		b = utf8.AppendRune(b, r)
	}
	return b
}
