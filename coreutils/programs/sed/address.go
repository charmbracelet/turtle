package sed

import "errors"

// address parses an address, returning nil when the next character doesn't
// start one.
func (p *parser) address() (*address, error) {
	switch c := p.peek(); {
	case c == '$':
		p.i++
		return &address{last: true}, nil
	case c >= '0' && c <= '9':
		n, err := p.number()
		if err != nil {
			return nil, err
		}
		if p.peek() == '~' {
			if p.posix {
				return nil, gnuErr("the first~step address")
			}
			p.i++
			step, err := p.number()
			if err != nil {
				return nil, errors.New("missing step after ~")
			}
			if step <= 0 {
				return nil, errors.New("step can't be 0")
			}
			return &address{line: n, step: step}, nil
		}
		if n == 0 {
			if p.posix {
				return nil, gnuErr("the 0 address")
			}
			return &address{zero: true}, nil
		}
		return &address{line: n}, nil
	case c == '/':
		return p.regexAddress('/')
	case c == '\\':
		p.i++
		d := p.peek()
		if d == 0 || d == '\\' || d == '\n' {
			return nil, errors.New("invalid regular expression delimiter")
		}
		return p.regexAddress(d)
	}
	return nil, nil
}

// rangeEnd parses the second address of a range, which the GNU extensions
// also let be a count of lines from the first one (+N) or the next multiple
// of a divisor (~N).
func (p *parser) rangeEnd() (*address, error) {
	switch p.peek() {
	case '+':
		if p.posix {
			return nil, gnuErr("the addr1,+N address")
		}
		p.i++
		n, err := p.number()
		if err != nil {
			return nil, errors.New("missing number after +")
		}
		return &address{line: n, rel: n}, nil
	case '~':
		if p.posix {
			return nil, gnuErr("the addr1,~N address")
		}
		p.i++
		n, err := p.number()
		if err != nil {
			return nil, errors.New("missing number after ~")
		}
		if n <= 0 {
			return nil, errors.New("the number after ~ must be positive")
		}
		return &address{line: n, mod: n}, nil
	}
	return p.address()
}

// regexAddress parses a context address, whose regular expression is
// delimited by the given character. The opening delimiter was consumed. The
// I and M modifiers of GNU, uppercase only since a command letter may
// follow, select case-insensitive and multi-line matching.
func (p *parser) regexAddress(delim byte) (*address, error) {
	p.i++
	re, err := p.scanDelimited(delim, scanRE)
	if err != nil {
		return nil, errors.New("unterminated regular expression")
	}
	fold, multi := false, false
	for {
		switch p.peek() {
		case 'I':
			if p.posix {
				return nil, gnuErr("the I modifier of an address")
			}
			fold = true
			p.i++
		case 'M':
			if p.posix {
				return nil, gnuErr("the M modifier of an address")
			}
			multi = true
			p.i++
		default:
			compiled, err := p.compileRE(re, fold, multi)
			if err != nil {
				return nil, err
			}
			return &address{re: compiled}, nil
		}
	}
}
