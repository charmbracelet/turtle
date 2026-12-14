package numfmt

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	"charm.land/turtle/coreutils/internal/numparse"
)

// digitsValue reads a run of decimal digits as a number.
func digitsValue(digits string) *big.Int {
	n := big.NewInt(0)
	for i := 0; i < len(digits); i++ {
		n.Mul(n, tenInt)
		n.Add(n, big.NewInt(int64(digits[i]-'0')))
	}
	return n
}

func pow10(n int) *big.Int {
	return new(big.Int).Exp(tenInt, big.NewInt(int64(n)), nil)
}

// scaleBase returns the base a unit family scales by. The auto one starts at
// the SI powers and switches to the binary ones when the suffix carries the i
// of the IEC names.
func scaleBase(s scale) int64 {
	if s == scaleIEC || s == scaleIECI {
		return 1024
	}
	return 1000
}

// render writes the value as the options ask for, with the padding and the
// text of the format string around it.
func (pr *printer) render(v *big.Rat, prec int) (string, error) {
	precUsed := prec
	if pr.precision >= 0 {
		precUsed = pr.precision
	}
	digits := decimalExponent(v)
	if pr.opts.to == scaleNone && digits+precUsed > maxPrintDigits {
		if precUsed > 0 {
			return "", pr.badInput(
				"value/precision too large to be printed: '%s/%d' (consider using --to)",
				shortText(v), precUsed)
		}
		return "", pr.badInput("value too large to be printed: '%s' (consider using --to)", shortText(v))
	}
	if digits > maxInputDigits-1 {
		return "", pr.badInput("value too large to be printed: '%s' (cannot handle values > 999Q)", shortText(v))
	}
	text, tooLarge := pr.humanize(v, precUsed)
	if tooLarge {
		return "", pr.badInput("value too large to be printed: '%s' (cannot handle values > 999Q)", shortText(v))
	}
	return pr.decorate(text), nil
}

// humanize writes the value with the output scale, rounding it to the
// precision the input or the format decided. It reports a value which scales
// past the largest suffix as too large.
func (pr *printer) humanize(v *big.Rat, prec int) (string, bool) {
	if pr.opts.to == scaleNone {
		return pr.written(roundAt(v, prec, pr.opts.round), prec, false) + pr.opts.suffix, false
	}
	base := new(big.Rat).SetInt(big.NewInt(scaleBase(pr.opts.to)))
	scaled, power := scaleDown(v, base)
	adjust := 0
	if pr.precision >= 0 {
		adjust = min(power*3, pr.precision)
	} else if abs(scaled).Cmp(tenRat) < 0 {
		adjust = 1
	}
	scaled = new(big.Rat).SetFrac(roundAt(scaled, adjust, pr.opts.round), pow10(adjust))
	if abs(scaled).Cmp(base) >= 0 {
		scaled = new(big.Rat).Quo(scaled, base)
		power++
	}
	if power > maxSuffixPower {
		return "", true
	}
	out := pr.precision
	if out < 0 {
		out = boolInt(scaled.Sign() != 0 && abs(scaled).Cmp(tenRat) < 0 && power > 0)
	}
	return pr.written(roundEven(scaled, out), out, scaled.Sign() < 0) +
		pr.unitSeparator(power) + powerSuffix(power, pr.opts.to) + pr.opts.suffix, false
}

// unitSeparator returns what the run writes between a number and its unit
// letters, which is nothing at all when the number needs no letters.
func (pr *printer) unitSeparator(power int) string {
	if power == 0 || !pr.opts.unitSepSet {
		return ""
	}
	return pr.opts.unitSep
}

// written renders a value rounded to the given digits, with the leading zeros
// the width of a format asked for. A value which rounds to a zero keeps the
// sign it had, as the C conversion GNU prints with does.
func (pr *printer) written(n *big.Int, digits int, neg bool) string {
	s := zeroPad(fixed(n, digits), pr.zeroPad)
	if neg && n.Sign() == 0 && !strings.HasPrefix(s, "-") {
		s = "-" + s
	}
	return s
}

// fixed writes a value rounded to the given digits, with its decimal point.
func fixed(n *big.Int, digits int) string {
	s := n.String()
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	if len(s) <= digits {
		s = strings.Repeat("0", digits+1-len(s)) + s
	}
	if digits > 0 {
		s = s[:len(s)-digits] + "." + s[len(s)-digits:]
	}
	if neg {
		s = "-" + s
	}
	return s
}

// powerSuffix returns the unit letters of a scaled number: the lowercase k of
// the SI names for the first power, and the i of the IEC ones when those are
// the family asked for.
func powerSuffix(power int, to scale) string {
	if power == 0 {
		return ""
	}
	letters := string(powerLetters[power-1])
	if to == scaleSI && power == 1 {
		letters = "k"
	}
	if to == scaleIECI {
		letters += "i"
	}
	return letters
}

// powerLetters holds the letter of each power of a scale, from the first one
// past a plain count.
const powerLetters = "KMGTPEZYRQ"

// zeroPad writes a number with the leading zeros the width of a format asked
// for, which the sign of the number comes before.
func zeroPad(s string, width int64) string {
	if width <= 0 {
		return s
	}
	n := int(width) - utf8.RuneCountInString(s)
	if n <= 0 {
		return s
	}
	if strings.HasPrefix(s, "-") {
		return "-" + strings.Repeat("0", n) + s[1:]
	}
	return strings.Repeat("0", n) + s
}

// decorate writes a number with the spaces the padding asks for and the text
// of the format string around it.
func (pr *printer) decorate(text string) string {
	var pad int64
	if pr.padding != 0 {
		w := int64(utf8.RuneCountInString(text))
		switch {
		case pr.padding < 0 && pr.padding < -w:
			pad = pr.padding + w
		case pr.padding > 0 && w < pr.padding:
			pad = pr.padding - w
		}
	}
	var b strings.Builder
	b.WriteString(pr.prefix)
	if pad > 0 {
		b.WriteString(strings.Repeat(" ", int(pad)))
	}
	b.WriteString(text)
	if pad < 0 {
		b.WriteString(strings.Repeat(" ", int(-pad)))
	}
	b.WriteString(pr.postfix)
	return b.String()
}

// parseFormat reads the --format string, which must hold one '%f' directive
// with only the modifiers GNU allows, and keeps what it selects: the padding
// and the alignment, the leading zeros, the grouping and the precision, along
// with the text which stands around the directive.
func (pr *printer) parseFormat(f string) error {
	i, prefixLen, ok := pr.formatStart(f)
	if !ok {
		return &valueError{fmt.Sprintf("format '%s' has no %% directive", f)}
	}
	pr.prefix = f[:prefixLen]

	i, zero := i+1, false
	for {
		skip := 0
		for i+skip < len(f) && f[i+skip] == ' ' {
			skip++
		}
		i += skip
		if i < len(f) && f[i] == '\'' {
			pr.grouping, i = true, i+1
			continue
		}
		if i < len(f) && f[i] == '0' {
			zero, i = true, i+1
			continue
		}
		if skip == 0 {
			break
		}
	}
	i, err := pr.formatWidth(f, i, zero)
	if err != nil {
		return err
	}
	if i >= len(f) {
		return &valueError{fmt.Sprintf("format '%s' ends in %%", f)}
	}
	if f[i] == '.' {
		next, err := pr.formatPrecision(f, i+1)
		if err != nil {
			return err
		}
		i = next
	}
	if i >= len(f) || f[i] != 'f' {
		return badDirective(f)
	}
	return pr.formatPostfix(f, i+1)
}

// formatStart returns where the single directive of a format string starts,
// along with where the text before it ends, past the '%%' which stand for a
// literal percent.
func (pr *printer) formatStart(f string) (directive, prefixLen int, ok bool) {
	for i := 0; i < len(f); i += 1 + boolInt(f[i] == '%') {
		if f[i] == '%' && !(i+1 < len(f) && f[i+1] == '%') {
			return i, prefixLen, true
		}
		prefixLen++
	}
	return 0, 0, false
}

// formatWidth keeps the padding a directive asks for: a negative width
// left-aligns the numbers, a positive one right-aligns them unless the zero
// flag asked for leading zeros instead. It returns where the directive goes
// on. A width past what one number may be padded with is refused, where GNU
// clamps it and then fails to pad.
func (pr *printer) formatWidth(f string, i int, zero bool) (int, error) {
	pad, next, over := scanIntFull(f, i)
	if over || pad > maxOutputWidth || pad < -maxOutputWidth {
		return next, badDirective(f)
	}
	if pad != 0 {
		if pr.opts.debug && pr.padding != 0 && !(zero && pad > 0) {
			pr.warnf("--format padding overriding --padding")
		}
		switch {
		case pad < 0:
			pr.padding = pad
		case zero:
			pr.zeroPad = pad
		default:
			pr.padding = pad
		}
	}
	return next, nil
}

// badDirective reports a format string whose directive takes more than the
// modifiers GNU allows.
func badDirective(f string) error {
	return &valueError{fmt.Sprintf(
		"invalid format '%s', directive must be %%[0]['][-][N][.][N]f", f)}
}

// formatPrecision reads the digits a directive prints with, which come right
// after its decimal point, and returns where the directive goes on. A number
// of digits past what one number may be printed with is refused, where GNU
// takes any its counter holds and then fails to print.
func (pr *printer) formatPrecision(f string, i int) (int, error) {
	bad := &valueError{fmt.Sprintf("invalid precision in format '%s'", f)}
	if i < len(f) && (isBlank(f[i]) || f[i] == '+') {
		return i, bad
	}
	prec, next, over := scanIntFull(f, i)
	if over || prec < 0 || prec > maxOutputWidth {
		return next, bad
	}
	pr.precision = int(prec)
	return next, nil
}

// formatPostfix keeps the text which follows the directive, and refuses a
// format which holds one more of them.
func (pr *printer) formatPostfix(f string, i int) error {
	end := i
	for i < len(f) {
		if f[i] == '%' && (i+1 >= len(f) || f[i+1] != '%') {
			return &valueError{fmt.Sprintf("format '%s' has too many %% directives", f)}
		}
		i += 1 + boolInt(f[i] == '%')
	}
	pr.postfix = f[end:]
	return nil
}

// scanIntFull reads the integer constant which starts at i of a format
// string, with the blanks and the sign C takes, and returns its value along
// with where it ends, telling apart the ones which overflow a counter from the
// ones which don't.
func scanIntFull(s string, i int) (int64, int, bool) {
	j := i
	for j < len(s) && isBlank(s[j]) {
		j++
	}
	neg := j < len(s) && s[j] == '-'
	if j < len(s) && (s[j] == '-' || s[j] == '+') {
		j++
	}
	start := j
	for j < len(s) && numparse.IsDigit(s[j]) {
		j++
	}
	if start == j {
		return 0, i, false
	}
	n, err := strconv.ParseInt(s[start:j], 10, 64)
	if err != nil {
		if neg {
			return math.MinInt64, j, true
		}
		return math.MaxInt64, j, true
	}
	if neg {
		n = -n
	}
	return n, j, false
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// The base an unscaled value is measured in.
var (
	tenInt = big.NewInt(10)
	tenRat = new(big.Rat).SetInt(tenInt)
)

// scaleDown divides a value by the base while it holds, and returns it with
// the number of times it went down.
func scaleDown(v, base *big.Rat) (*big.Rat, int) {
	scaled := new(big.Rat).Set(v)
	power := 0
	for abs(scaled).Cmp(base) >= 0 {
		scaled.Quo(scaled, base)
		power++
	}
	return scaled, power
}

// abs returns the magnitude of a value.
func abs(v *big.Rat) *big.Rat {
	if v.Sign() < 0 {
		return new(big.Rat).Neg(v)
	}
	return v
}

// roundAt returns a value rounded to the given digits with the mode of the
// run. The nearest one settles a half away from zero, as the C code which adds
// one and truncates does.
func roundAt(v *big.Rat, digits int, m roundMode) *big.Int {
	if digits < 0 {
		digits = 0
	}
	scaled := new(big.Rat).Mul(v, new(big.Rat).SetInt(pow10(digits)))
	num, den := scaled.Num(), scaled.Denom()
	n := new(big.Int).Quo(num, den)
	rem := new(big.Int).Sub(num, new(big.Int).Mul(n, den))
	if rem.Sign() == 0 {
		return n
	}
	switch m {
	case roundUp:
		if rem.Sign() > 0 {
			return n.Add(n, big.NewInt(1))
		}
		return n
	case roundDown:
		if rem.Sign() < 0 {
			return n.Sub(n, big.NewInt(1))
		}
		return n
	case roundToZero:
		return n
	case roundNearest:
		if new(big.Int).Lsh(rem.Abs(rem), 1).Cmp(den) < 0 {
			return n
		}
	}
	return n.Add(n, big.NewInt(int64(scaled.Sign())))
}

// roundEven returns a value rounded to the given digits the way the C
// conversion of GNU prints one: to the nearest, with the ties to the even
// neighbor.
func roundEven(v *big.Rat, digits int) *big.Int {
	if digits < 0 {
		digits = 0
	}
	scaled := new(big.Rat).Mul(v, new(big.Rat).SetInt(pow10(digits)))
	num, den := scaled.Num(), scaled.Denom()
	n := new(big.Int).Quo(num, den)
	rem := new(big.Int).Sub(num, new(big.Int).Mul(n, den))
	sign := big.NewInt(int64(scaled.Sign()))
	switch new(big.Int).Lsh(rem.Abs(rem), 1).Cmp(den) {
	case 1:
		return n.Add(n, sign)
	case 0:
		if n.Bit(0) == 1 {
			return n.Add(n, sign)
		}
	}
	return n
}

// decimalExponent returns how many times a value divides by ten before
// falling below it, which is the number of digits its integer part holds.
func decimalExponent(v *big.Rat) int {
	_, power := scaleDown(v, tenRat)
	return power
}

// shortText names a value in the diagnostics, with the six significant digits
// of the C conversion they use.
func shortText(v *big.Rat) string {
	f, _ := v.Float64()
	return strconv.FormatFloat(f, 'g', 6, 64)
}
