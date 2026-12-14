package bc

import (
	"context"
	"io"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// The limits this implementation imposes where POSIX leaves them to the
// application environment. All are far above the minimums the standard
// requires, and keep a runaway program from exhausting the memory.
const (
	maxScale  = 1 << 16 // the largest value of the scale register
	maxBase   = 1 << 16 // the largest value of the obase register
	maxDim    = 1 << 16 // the number of elements of an array
	maxString = 1 << 16 // the BC_STRING_MAX length of a string constant
	maxExp    = 1 << 20 // the largest absolute value of an exponent
	maxDigits = 1 << 20 // the largest working digit count of a number

	// lineLen is the width numeric output is wrapped at, with a backslash
	// ending every continued line.
	lineLen = 70

	// maxNumberText is how many digit characters one numeric constant may
	// hold. It is a bound on the input text, not on the numbers the program
	// computes, and it keeps a constant of leading zeros from being read at
	// all when it is beyond any use.
	maxNumberText = 8 * maxDigits

	// ctxEvery is how many tokens, statements or digits pass between two
	// looks at the context.
	ctxEvery = 1024
)

// errDivZero is the division or modulo by zero diagnostic.
var errDivZero = &runtimeError{Msg: "divide by zero"}

// errTooManyDigits is the diagnostic of a number which would hold more digits
// than the limit allows.
func errTooManyDigits() error {
	return runtimeErrf("number to contain too many digits")
}

// powGuard is how many digits a power keeps above the scale of its answer,
// which is where the rounding of every truncated product accumulates.
const powGuard = 64

// boundedVal builds a value, refusing one which holds more than limit
// significant decimal digits. Every number a program creates passes through
// it, so the digit count limits reports is the one that is kept.
func boundedVal(uns *big.Int, scale, limit int) (value, error) {
	if overDigits(uns, limit) {
		return value{}, errTooManyDigits()
	}
	return newVal(uns, scale), nil
}

// overDigits reports whether an integer holds more than limit decimal digits,
// that is, whether it reaches 10^limit. The bit length answers most calls, and
// the rest needs one comparison rather than a decimal conversion.
func overDigits(n *big.Int, limit int) bool {
	if limit <= 0 || n.Sign() == 0 {
		return false
	}
	switch bits := n.BitLen(); {
	case bits <= 3*limit:
		// 2^(3*limit) stays below 10^limit.
		return false
	case bits > 4*limit:
		// 2^(4*limit) is above 10^limit.
		return true
	}
	abs := new(big.Int).Abs(n)
	return abs.Cmp(pow10(limit)) >= 0
}

// overLen reports whether a constant of that many significant digits of the
// base cannot fit in limit decimal digits, which refuses a huge one before it
// is built. base^(digits-1) is a lower bound of the value, and the margin
// keeps the rounding of the logarithm from refusing one which fits.
func overLen(digits, base, limit int) bool {
	if digits <= 1 {
		return false
	}
	return float64(digits-1)*math.Log10(float64(base)) > float64(limit)+1
}

// value is a fixed-point decimal: uns over 10^scale. The scale is kept even
// when the unscaled integer ends in zeros, because it is what the output
// shows and what the scale rules of the operators work from.
type value struct {
	uns   *big.Int
	scale int
}

func newVal(uns *big.Int, scale int) value {
	return value{uns: uns, scale: scale}
}

func zeroVal(scale int) value {
	return value{uns: big.NewInt(0), scale: scale}
}

func intVal(n int) value {
	return value{uns: big.NewInt(int64(n)), scale: 0}
}

func (v value) isZero() bool { return v.uns.Sign() == 0 }

// neg returns the negative of v, keeping its scale.
func (v value) neg() value {
	return newVal(new(big.Int).Neg(v.uns), v.scale)
}

// at returns the unscaled integer of v read at the given scale, truncating
// when the scale shrinks and shifting when it grows.
func (v value) at(scale int) *big.Int {
	uns := new(big.Int).Set(v.uns)
	switch {
	case scale < v.scale:
		uns.Quo(uns, pow10(v.scale-scale))
	case scale > v.scale:
		uns.Mul(uns, pow10(scale-v.scale))
	}
	return uns
}

func (v value) integer() *big.Int {
	if v.scale == 0 {
		return new(big.Int).Set(v.uns)
	}
	return new(big.Int).Quo(v.uns, pow10(v.scale))
}

func (v value) cmp(o value) int {
	if v.scale == o.scale {
		return v.uns.Cmp(o.uns)
	}
	if v.scale > o.scale {
		return v.at(v.scale).Cmp(o.at(v.scale))
	}
	return v.at(o.scale).Cmp(o.at(o.scale))
}

// digits returns the number of significant decimal digits of the value, which
// is what the length function counts. A zero counts its scale, because those
// are the digits the value holds, and never nothing.
func (v value) digits() int {
	if v.isZero() {
		return max(1, v.scale)
	}
	return len(v.uns.String()) - boolToInt(v.uns.Sign() < 0)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// pow10Table holds the small powers of ten, which the rescaling of nearly
// every operation needs.
var pow10Table = func() [64]*big.Int {
	var table [64]*big.Int
	n := big.NewInt(1)
	for i := range table {
		table[i] = new(big.Int).Set(n)
		n.Mul(n, big.NewInt(10))
	}
	return table
}()

func pow10(e int) *big.Int {
	if e < len(pow10Table) {
		return pow10Table[e]
	}
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(e)), nil)
}

func powInt(base, e int) *big.Int {
	return new(big.Int).Exp(big.NewInt(int64(base)), big.NewInt(int64(e)), nil)
}

func add(a, b value) (value, error) {
	scale := max(a.scale, b.scale)
	return boundedVal(new(big.Int).Add(a.at(scale), b.at(scale)), scale, maxDigits)
}

func sub(a, b value) (value, error) {
	scale := max(a.scale, b.scale)
	return boundedVal(new(big.Int).Sub(a.at(scale), b.at(scale)), scale, maxDigits)
}

// mul returns the product at the scale the specification asks for: the sum
// of the scales, capped by the largest of it and the two scales themselves.
func mul(a, b value, scale int) (value, error) {
	full := a.scale + b.scale
	want := min(full, max(scale, a.scale, b.scale))
	uns := new(big.Int).Mul(a.uns, b.uns)
	if want < full {
		uns.Quo(uns, pow10(full-want))
	}
	return boundedVal(uns, want, maxDigits)
}

// quo returns the quotient truncated at the given scale.
func quo(a, b value, scale int) (value, error) {
	if b.isZero() {
		return value{}, errDivZero
	}
	uns := new(big.Int).Mul(a.uns, pow10(b.scale+scale))
	den := new(big.Int).Mul(b.uns, pow10(a.scale))
	uns.Quo(uns, den)
	return boundedVal(uns, scale, maxDigits)
}

// rem returns the remainder the specification defines: a minus the quotient
// of a and b at the current scale, times b, at the scale max(scale+scale(b),
// scale(a)).
func rem(a, b value, scale int) (value, error) {
	q, err := quo(a, b, scale)
	if err != nil {
		return value{}, err
	}
	want := max(scale+b.scale, a.scale)
	left := a.at(want)
	right := new(big.Int).Mul(q.uns, b.uns)
	right.Mul(right, pow10(want-q.scale-b.scale))
	return boundedVal(new(big.Int).Sub(left, right), want, maxDigits)
}

// intOf returns the integer value of v, failing when it is not an integer,
// as the exponent of an exponentiation has to be.
func intOf(v value) (*big.Int, error) {
	n := v.integer()
	if v.scale > 0 {
		back := new(big.Int).Mul(n, pow10(v.scale))
		if back.Cmp(v.uns) != 0 {
			return nil, runtimeErrf("exponent must be an integer")
		}
	}
	if n.BitLen() > 64 {
		return nil, runtimeErrf("exponent too large")
	}
	return n, nil
}

// pow returns a raised to the integer power b. A positive exponent keeps the
// result at the scale the specification derives from the scale of a, and a
// negative one computes the reciprocal at the current scale.
func pow(a, b value, scale int) (value, error) {
	exp, err := intOf(b)
	if err != nil {
		return value{}, err
	}
	size := new(big.Int).Abs(exp)
	if !size.IsUint64() || size.Uint64() > maxExp {
		return value{}, runtimeErrf("exponent too large")
	}
	power := int(size.Uint64())
	if power == 0 {
		return zeroVal(0).addOne(), nil
	}
	if a.isZero() {
		if exp.Sign() < 0 {
			return value{}, errDivZero
		}
		// Zero to a positive power is zero at the scale the formula gives,
		// which is how many of its digits the result keeps.
		return zeroVal(min(a.scale*power, max(scale, a.scale))), nil
	}
	want := scale
	if exp.Sign() >= 0 {
		want = min(a.scale*power, max(scale, a.scale))
	}
	uns, err := powDigits(a, power, want, exp.Sign() < 0)
	if err != nil {
		return value{}, err
	}
	if a.uns.Sign() < 0 && power%2 == 1 {
		uns.Neg(uns)
	}
	return boundedVal(uns, want, maxDigits)
}

// powDigits returns the unscaled integer of a raised to power, read at the
// scale want, and of its reciprocal when recip is set.

// The power is taken in fixed point: each product is cut back to the working
// scale, so the number built is the answer plus a guard, never the exact power
// whose width grows with the exponent. Cutting a product down loses less than
// one unit of that scale, so after m of them the true value sits between the
// computed one and that many units above it. When both ends of that interval
// truncate to the same digits the answer is exact; otherwise the guard doubles
// and the pass runs again, until it is or the guard reaches the width the
// operand's own scale allows, where the interval can no longer straddle.
func powDigits(a value, power, want int, recip bool) (*big.Int, error) {
	abs := new(big.Int).Abs(a.uns)
	digits := digitsOf(abs)
	// An upper bound on the whole-number digits the outcome can hold: the
	// base is below 10^(d-s), and its reciprocal below 10^(s-d+1).
	idBound := min(power*max(digits-a.scale, a.scale-digits+1)+1, maxDigits)
	// Beyond the operand's own scale the dropped digits of the exact power are
	// known to be zero, so no wider guard can tell the two ends apart.
	limit := max(a.scale*power-want, 0)

	guard := int64(powGuard)
	for {
		keep := want + idBound + int(guard)
		out, steps, err := powPass(abs, a.scale, power, want, recip, keep)
		if err != nil {
			return nil, err
		}
		shift := pow10(keep - want)
		low := new(big.Int).Quo(out, shift)
		if steps == 0 {
			return low, nil
		}
		high := new(big.Int).Quo(out.Add(out, big.NewInt(steps)), shift)
		if high.Cmp(low) == 0 || guard > int64(limit) {
			return low, nil
		}
		guard *= 2
	}
}

// powPass runs one fixed-point squaring of abs at the working scale keep. It
// returns the digits of the result at that scale and how many of them were cut
// away, which is the count of truncating products.
func powPass(abs *big.Int, scale, power, want int, recip bool, keep int) (*big.Int, int64, error) {
	// An exact power no wider than the working scale is taken whole: it needs
	// no guard, and big.Int raises it faster than a truncated squaring does.
	if full := scale * power; full <= keep {
		exact := new(big.Int).Exp(abs, big.NewInt(int64(power)), nil)
		if !recip {
			if full > want {
				exact.Quo(exact, pow10(full-want))
			}
		} else {
			// The last cut is the truncation the scale rules ask for, not a
			// loss, so the pass reports nothing dropped.
			num := pow10(full + want)
			exact.Quo(num, exact)
		}
		return exact.Mul(exact, pow10(keep-want)), 0, nil
	}

	base := new(big.Int)
	cuts := int64(0)
	switch {
	case !recip && keep >= scale:
		base.Mul(abs, pow10(keep-scale))
	case !recip:
		base.Quo(abs, pow10(scale-keep))
		cuts++
	default:
		// The reciprocal is only known to within a unit of the working scale,
		// and every product can carry that unit through, so the interval is
		// widened by the whole count of them rather than by one.
		base.Quo(pow10(scale+keep), abs)
		cuts += int64(power) + 1
	}

	out := new(big.Int).Set(pow10(keep))
	unit := pow10(keep)
	for p := power; p > 0; p >>= 1 {
		if p&1 == 1 {
			out = truncate(out.Mul(out, base), unit)
			cuts++
		}
		if out.Sign() == 0 {
			// A product below the working scale cannot come back.
			return big.NewInt(0), cuts, nil
		}
		if overDigits(out, maxDigits+keep) || overDigits(base, maxDigits+keep) {
			return nil, 0, errTooManyDigits()
		}
		if p > 1 {
			base = truncate(base.Mul(base, base), unit)
			cuts++
		}
	}
	return out, cuts, nil
}

// truncate cuts z back to the scale unit stands for.
func truncate(z, unit *big.Int) *big.Int {
	return z.Quo(z, unit)
}

// addOne returns the value plus one, keeping its scale.
func (v value) addOne() value {
	uns := new(big.Int).Add(v.uns, pow10(v.scale))
	return newVal(uns, v.scale)
}

// subOne returns the value minus one, keeping its scale.

func (v value) subOne() value {
	uns := new(big.Int).Sub(v.uns, pow10(v.scale))
	return newVal(uns, v.scale)
}

// sqrt returns the square root truncated at the larger of the current scale
// and the scale of the value, as the specification asks.
func sqrt(a value, scale int) (value, error) {
	if a.uns.Sign() < 0 {
		return value{}, runtimeErrf("square root of a negative number")
	}
	want := max(scale, a.scale)
	// The root of a number of t digits has ceil(t/2) of its own, so a
	// radicand shifted to the result scale more than twice as wide as the cap
	// cannot have a root inside it.
	if digitsOf(a.uns)+2*want-a.scale > 2*maxDigits+1 {
		return value{}, errTooManyDigits()
	}
	x := new(big.Int).Mul(a.uns, pow10(2*want-a.scale))
	return boundedVal(new(big.Int).Sqrt(x), want, maxDigits)
}

// digitsOf returns the number of decimal digits of an integer.
func digitsOf(n *big.Int) int {
	if n.Sign() == 0 {
		return 1
	}
	// The string of a big.Int is cheap enough here and exact.
	s := n.String()
	if s[0] == '-' {
		s = s[1:]
	}
	return len(s)
}

// parseDigits interprets a run of bc digit characters as an integer in the
// given base, keeping the value each digit stands for on its own even when the
// base is too small for it, which POSIX leaves undefined.
func parseDigits(text string, base int) (*big.Int, error) {
	if text == "" {
		return big.NewInt(0), nil
	}
	if n, ok := new(big.Int).SetString(text, base); ok {
		return n, nil
	}
	n := big.NewInt(0)
	b := big.NewInt(int64(base))
	for i := 0; i < len(text); i++ {
		d, err := digitValue(text[i])
		if err != nil {
			return nil, runtimeErrf("bad digit in a number")
		}
		n.Mul(n, b)
		n.Add(n, big.NewInt(int64(d)))
		if n.BitLen() > 5*maxDigits {
			return nil, errTooManyDigits()
		}
	}
	return n, nil
}

// digitValue returns the value a bc digit character stands for.
func digitValue(c byte) (int, error) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), nil
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, nil
	}
	return 0, runtimeErrf("bad digit")
}

// numLit is a numeric constant token: the digits before and after the radix
// point.
type numLit struct {
	integer string
	frac    string
}

// value converts the constant at the given input base. The scale is the
// number of digits after the radix point, and the fraction is truncated to
// it, which is what the specification's decimal computation asks for.
func (lit numLit) value(base int) (value, error) {
	if lit.integer == "" && lit.frac == "" {
		return value{}, runtimeErrf("bad number")
	}
	if overLen(lit.sigDigits(), base, maxDigits) {
		return value{}, errTooManyDigits()
	}
	whole, err := parseDigits(lit.integer, base)
	if err != nil {
		return value{}, err
	}
	scale := len(lit.frac)
	if scale == 0 {
		return boundedVal(whole, 0, maxDigits)
	}
	frac, err := parseDigits(lit.frac, base)
	if err != nil {
		return value{}, err
	}
	frac.Mul(frac, pow10(scale))
	frac.Quo(frac, powInt(base, scale))
	whole.Mul(whole, pow10(scale))
	whole.Add(whole, frac)
	return boundedVal(whole, scale, maxDigits)
}

// sigDigits returns how many source digits of the constant can reach the
// value: the leading zeros of the integer part are not significant, and the
// digits of a fraction only add to the value while an integer part shifts
// them, so "0.000" holds one digit and "1.000" holds four.
func (lit numLit) sigDigits() int {
	integer := strings.TrimLeft(lit.integer, "0")
	if integer != "" {
		return len(integer) + len(lit.frac)
	}
	if frac := strings.TrimLeft(lit.frac, "0"); frac != "" {
		return len(frac)
	}
	return 1
}

// fracLen returns the number of digits in the given base which carry the
// precision of scale decimal digits: the smallest count whose base reaches
// 10^scale. The estimate of the logarithm is corrected against the exact
// powers, so a large scale costs one exponentiation instead of a long loop.
func fracLen(scale, base int) int {
	if scale == 0 || base == 10 {
		return scale
	}
	ratio := math.Log(10) / math.Log(float64(base))
	n := max(int(math.Ceil(float64(scale)*ratio)), 1)
	for powInt(base, n).Cmp(pow10(scale)) < 0 {
		n++
	}
	for n > 1 && powInt(base, n-1).Cmp(pow10(scale)) >= 0 {
		n--
	}
	return n
}

// text renders the value in the given output base, following the steps of the
// specification: the sign, the integer part, then the fraction when the scale
// of the value is not zero and the value is not zero.
func (v value) text(base int) string {
	var b strings.Builder
	_ = v.emit(base, func(s string) error {
		b.WriteString(s)
		return nil
	})
	return b.String()
}

// emit hands the rendering of the value to emit piece by piece, so a very
// large number can reach the output while its digits are still computed.
func (v value) emit(base int, emit func(string) error) error {
	if v.isZero() {
		return emit("0")
	}
	abs := new(big.Int).Abs(v.uns)
	unit := pow10(v.scale)
	whole := new(big.Int).Quo(abs, unit)
	frac := new(big.Int).Rem(abs, unit)
	if v.uns.Sign() < 0 {
		if err := emit("-"); err != nil {
			return err
		}
	}
	if whole.Sign() != 0 {
		if err := emitWhole(whole, base, emit); err != nil {
			return err
		}
	}
	if v.scale > 0 {
		if err := emit("."); err != nil {
			return err
		}
		if err := emitFrac(frac, v.scale, base, emit); err != nil {
			return err
		}
	}
	return nil
}

// emitWhole writes a non-negative integer, whose digits are spaced decimal
// groups in a base above sixteen.
func emitWhole(n *big.Int, base int, emit func(string) error) error {
	if base <= 16 {
		return emit(strings.ToUpper(n.Text(base)))
	}
	width := groupWidth(base)
	for _, d := range baseDigits(n, base) {
		if err := emit(" " + pad(d, width)); err != nil {
			return err
		}
	}
	return nil
}

// emitFrac writes the fraction, given as its digits over 10^scale, in the
// output base. Only the most significant fractional digit of a base above
// sixteen goes without a space before it.
func emitFrac(frac *big.Int, scale, base int, emit func(string) error) error {
	n := fracLen(scale, base)
	if n == 0 {
		return nil
	}
	scaled := new(big.Int).Mul(frac, powInt(base, n))
	scaled.Quo(scaled, pow10(scale))
	if base <= 16 {
		text := strings.ToUpper(scaled.Text(base))
		if lead := n - len(text); lead > 0 {
			text = strings.Repeat("0", lead) + text
		}
		return emit(text)
	}
	digits := baseDigits(scaled, base)
	// The fraction is written with the whole count of its digits, so the
	// leading zeros of a small one stay visible.
	width := groupWidth(base)
	if lead := n - len(digits); lead > 0 {
		digits = append(make([]int, lead), digits...)
	}
	for i, d := range digits {
		piece := pad(d, width)
		if i > 0 {
			piece = " " + piece
		}
		if err := emit(piece); err != nil {
			return err
		}
	}
	return nil
}

func groupWidth(base int) int { return len(strconv.Itoa(base - 1)) }

// baseDigits returns the digits of a non-negative integer in the base, most
// significant first. The value is cut in halves instead of divided one digit
// at a time, which keeps the conversion of a very large number near the cost
// of the divisions themselves.
func baseDigits(n *big.Int, base int) []int {
	switch {
	case n.Sign() == 0:
		return []int{0}
	case base <= 16:
		return textDigits(n, base)
	}
	if n.IsUint64() {
		return smallDigits(n.Uint64(), base)
	}
	b := big.NewInt(int64(base))
	half := int(float64(n.BitLen())/math.Log2(float64(base))/2) + 1
	hi, lo := new(big.Int), new(big.Int)
	power := new(big.Int)
	for {
		power.Exp(b, big.NewInt(int64(half)), nil)
		hi.QuoRem(n, power, lo)
		if hi.Sign() != 0 || half == 1 {
			break
		}
		half /= 2
	}
	head := baseDigits(hi, base)
	tail := baseDigits(lo, base)
	if len(tail) < half {
		tail = append(make([]int, half-len(tail)), tail...)
	}
	return append(head, tail...)
}

// textDigits reads the digits of a base which has one character for each.
func textDigits(n *big.Int, base int) []int {
	text := strings.ToUpper(n.Text(base))
	digits := make([]int, len(text))
	for i := 0; i < len(text); i++ {
		d, err := digitValue(text[i])
		if err != nil {
			return []int{0}
		}
		digits[i] = d
	}
	return digits
}

// smallDigits splits a value which fits a word into its digits in the base.
func smallDigits(u uint64, base int) []int {
	var digits []int
	for u > 0 {
		digits = append(digits, int(u%uint64(base)))
		u /= uint64(base)
	}
	slices.Reverse(digits)
	return digits
}

// numberWriter sends a number to the output, wrapping every continued line
// with a backslash and giving up when the context is done.
type numberWriter struct {
	ctx    context.Context
	w      io.Writer
	buf    []byte
	column int
}

func (nw *numberWriter) write(s string) error {
	for i := 0; i < len(s); i++ {
		if nw.column == lineLen-1 {
			nw.buf = append(nw.buf, '\\', '\n')
			nw.column = 0
		}
		nw.buf = append(nw.buf, s[i])
		nw.column++
		if len(nw.buf) >= readChunk {
			if err := nw.flush(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (nw *numberWriter) newline() {
	nw.buf = append(nw.buf, '\n')
	nw.column = 0
}

func (nw *numberWriter) flush() error {
	if err := nw.ctx.Err(); err != nil {
		return err
	}
	if len(nw.buf) == 0 {
		return nil
	}
	want := len(nw.buf)
	written, err := nw.w.Write(nw.buf)
	nw.buf = nw.buf[:0]
	if err != nil {
		return err
	}
	if written < want {
		return io.ErrShortWrite
	}
	return nil
}

// pad writes n right aligned in a field of the given width, filled with
// zeros.
func pad(n, width int) string {
	text := strconv.Itoa(n)
	if lead := width - len(text); lead > 0 {
		return repeatZero(lead) + text
	}
	return text
}

func repeatZero(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat("0", n)
}
