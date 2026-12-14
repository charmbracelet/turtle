package numfmt

import (
	"errors"
	"math/big"
	"strings"

	"charm.land/turtle/coreutils/internal/numparse"
)

// errEcho tells the caller to write a field as it was read, which the
// --invalid modes other than abort let the run go on with.
var errEcho = errors.New("write the input as it came")

// errAbort tells the caller to stop the run, which is what --invalid=abort
// asks for.
var errAbort = errors.New("abort on the invalid input")

// scan reads the value held by a number which starts at the first non-blank
// byte of s, along with the digits which follow its decimal point, taking the
// unit suffixes the --from family accepts.
func (pr *printer) scan(s string) (*big.Rat, int, error) {
	sc := &scanner{s: s}
	neg := sc.eat('-')
	intRun, fracRun, loss, err := sc.runs()
	switch {
	case errors.Is(err, errTooLarge):
		return nil, 0, pr.badInput("value too large to be converted: '%s'", s)
	case errors.Is(err, errNoNumber):
		return nil, 0, pr.badInput("invalid number: '%s'", s)
	}
	base, power, prec, err := pr.scanUnit(sc, s, len(fracRun))
	switch {
	case errors.Is(err, errBadSuffix):
		return nil, 0, pr.badInput("invalid suffix in input: '%s'", s)
	case err != nil:
		return nil, 0, err
	}
	if sc.more() {
		return nil, 0, pr.badInput("invalid suffix in input '%s': '%s'", s, sc.rest())
	}
	mult := big.NewInt(1)
	for range power {
		mult.Mul(mult, big.NewInt(base))
	}
	v := new(big.Rat).SetInt(digitsValue(intRun + fracRun))
	if f := len(fracRun); f > 0 {
		v.Quo(v, new(big.Rat).SetInt(pow10(f)))
	}
	if neg {
		v.Neg(v)
	}
	v.Mul(v, new(big.Rat).SetInt(mult))
	if loss && pr.opts.debug {
		pr.warnf("large input value '%s': possible precision loss", s)
	}
	return v, prec, nil
}

// runs reads the digits of a number on both sides of its decimal point, and
// reports the two ways they fail: a run longer than numfmt converts at all,
// and a text left without the digits of a number.
func (sc *scanner) runs() (intRun, fracRun string, loss bool, err error) {
	intRun, sig := sc.digits()
	if sig > maxInputDigits {
		return "", "", false, errTooLarge
	}
	loss = sig > maxPrintDigits
	if !sc.eat('.') {
		if intRun == "" {
			return "", "", false, errNoNumber
		}
		return intRun, "", loss, nil
	}
	fracRun, sig = sc.digits()
	if sig > maxInputDigits {
		return "", "", false, errTooLarge
	}
	loss = loss || sig > maxPrintDigits
	if fracRun == "" && !sc.at('.') {
		return "", "", false, errNoNumber
	}
	return intRun, fracRun, loss, nil
}

// The ways the digits and the suffix of an input number fail, which the caller
// diagnoses with the whole text they were read from.
var (
	errTooLarge  = errors.New("value too large to be converted")
	errNoNumber  = errors.New("no digits to make a number")
	errBadSuffix = errors.New("no suffix letter")
)

// scanUnit reads the unit suffix of a number, if it has one, and returns the
// base it scales by with the power of the suffix. The precision of the output
// starts at the one it's given, which a suffix resets: the scale of the unit
// decides it.
func (pr *printer) scanUnit(sc *scanner, s string, prec int) (base int64, power int, out int, err error) {
	base, out = scaleBase(pr.opts.from), prec
	if !sc.more() {
		return base, 0, out, nil
	}
	// The separator of the run leads the suffix when it matches, and a blank
	// or a non-breaking space does otherwise. An empty separator matches at
	// once, which leaves no room for either: that's how a run turns the
	// blanks off.
	switch {
	case pr.opts.unitSepSet && pr.opts.unitSep == "":
	case pr.opts.unitSepSet && strings.HasPrefix(sc.rest(), pr.opts.unitSep):
		sc.i += len(pr.opts.unitSep)
	default:
		sc.skipSpace()
	}
	if !sc.more() {
		return base, 0, out, nil
	}
	power = suffixPower(sc.peek())
	if power == 0 {
		sc.skipBlanks()
		if sc.more() {
			return 0, 0, 0, errBadSuffix
		}
		return base, 0, out, nil
	}
	if pr.opts.from == scaleNone {
		return 0, 0, 0, pr.badInput("rejecting suffix in input: '%s' (consider using --from)", s)
	}
	sc.i++
	if pr.opts.from == scaleAuto && sc.eat('i') {
		base = 1024
	} else if pr.opts.from == scaleIECI && !sc.eat('i') {
		return 0, 0, 0, pr.badInput("missing 'i' suffix in input: '%s' (e.g Ki/Mi/Gi)", s)
	}
	sc.skipBlanks()
	return base, power, 0, nil
}

// scanner walks over the bytes of an input number.
type scanner struct {
	s string
	i int
}

func (sc *scanner) more() bool { return sc.i < len(sc.s) }

func (sc *scanner) peek() byte {
	if !sc.more() {
		return 0
	}
	return sc.s[sc.i]
}

// at reports whether the scanner stands on a byte, without moving past it.
func (sc *scanner) at(c byte) bool { return sc.more() && sc.peek() == c }

// eat moves past the next byte when it's c, and reports whether it did.
func (sc *scanner) eat(c byte) bool {
	if !sc.at(c) {
		return false
	}
	sc.i++
	return true
}

func (sc *scanner) rest() string { return sc.s[sc.i:] }

// skipSpace moves past the single character which may lead a unit suffix: a
// blank or the non-breaking space the specification accepts along with it.
func (sc *scanner) skipSpace() {
	if sc.more() && isBlank(sc.peek()) {
		sc.i++
		return
	}
	if strings.HasPrefix(sc.s[sc.i:], nbsp) {
		sc.i += len(nbsp)
	}
}

// nbsp is the non-breaking space character, in the bytes one of them takes.
const nbsp = "\u00a0"

// skipBlanks moves past every blank left in the input.
func (sc *scanner) skipBlanks() {
	for sc.more() && isBlank(sc.peek()) {
		sc.i++
	}
}

// digits reads the run of decimal digits the scanner stands on and returns it
// with the count of its significant digits, which leaves the leading zeros
// out.
func (sc *scanner) digits() (string, int) {
	start := sc.i
	for sc.more() && numparse.IsDigit(sc.peek()) {
		sc.i++
	}
	run := sc.s[start:sc.i]
	sig := 0
	for i := 0; i < len(run); i++ {
		if sig != 0 || run[i] != '0' {
			sig++
		}
	}
	return run, sig
}
