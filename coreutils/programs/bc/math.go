package bc

import (
	"math/big"
)

// The math library the -l option defines. Each function works at a precision
// comfortably above the scale the result is asked for, and the result is then
// truncated there, which is what the specification asks of them.

// mathGuard is the number of decimal digits the library keeps above the scale
// the result is asked for, so that truncating it there gives the right digit.
const mathGuard = 12

// errNoLimit reports a series which stopped without settling, which means the
// argument is beyond what this implementation works with.
var errNoLimit = &runtimeError{Msg: "result is not accurate enough"}

// maxBesselArg caps the argument of the Bessel function, whose series needs a
// number of terms and a working precision that both grow with it.
const maxBesselArg = 10000

// fi returns a small integer as a working float.
func fi(prec uint, n int64) *big.Float {
	return new(big.Float).SetPrec(prec).SetInt64(n)
}

// env holds the constants the library shares between the functions of one
// call, computed at the working precision of that call.
type env struct {
	prec uint
	one  *big.Float
	pi   *big.Float
	ln2  *big.Float
}

func newEnv(prec uint) (*env, error) {
	e := &env{prec: prec, one: fi(prec, 1)}
	e.ln2 = twoAtanh(prec, e.frac(1, 3))
	pi, err := machinPi(prec, e)
	if err != nil {
		return nil, err
	}
	e.pi = pi
	return e, nil
}

// frac returns the quotient of two small integers at the working precision.
func (e *env) frac(num, den int64) *big.Float {
	return new(big.Float).SetPrec(e.prec).Quo(fi(e.prec, num), fi(e.prec, den))
}

func fmul(prec uint, a, b *big.Float) *big.Float {
	return new(big.Float).SetPrec(prec).Mul(a, b)
}

func fadd(prec uint, a, b *big.Float) *big.Float {
	return new(big.Float).SetPrec(prec).Add(a, b)
}

func fsub(prec uint, a, b *big.Float) *big.Float {
	return new(big.Float).SetPrec(prec).Sub(a, b)
}

func fdiv(prec uint, a, b *big.Float) *big.Float {
	return new(big.Float).SetPrec(prec).Quo(a, b)
}

func fneg(a *big.Float) *big.Float {
	return new(big.Float).SetPrec(a.Prec()).Neg(a)
}

// fcopy returns a fresh copy of a, so that a running series cannot change the
// value it was handed.
func fcopy(prec uint, a *big.Float) *big.Float {
	return new(big.Float).SetPrec(prec).Copy(a)
}

// acc accumulates the terms of a series and stops when one of them falls
// below the working precision, or when the iteration bound is reached.
type acc struct {
	total *big.Float
	eps   *big.Float
	k     int
	limit int
	ok    bool
}

func newAcc(prec uint) *acc {
	one := fi(prec, 1)
	return &acc{
		total: new(big.Float).SetPrec(prec),
		eps:   one.SetMantExp(one, -int(prec)+8),
		limit: int(prec) + 1000,
	}
}

// add accumulates one term and reports whether the series must go on: a term
// below the working precision, or the iteration bound, ends it.
func (a *acc) add(t *big.Float) bool {
	a.total.Add(a.total, t)
	a.k++
	a.ok = new(big.Float).Abs(t).Cmp(a.eps) < 0
	return !a.ok && a.k < a.limit
}

// work returns the working precision for the current scale.
func (in *interp) work() uint {
	return uint((in.scale+mathGuard)*4) + 64
}

// widen adds the bits an argument of this magnitude costs, which is what the
// folding of a trigonometric argument and the powers of an exponential one
// lose.
func widen(v value) uint {
	digits := v.digits() - v.scale
	if digits < 1 {
		return 0
	}
	if digits > maxBesselArg {
		digits = maxBesselArg
	}
	return uint(float64(digits) * 3.4)
}

// float turns a value into a working number of the given precision.
func (v value) float(prec uint) *big.Float {
	num := new(big.Float).SetPrec(prec).SetInt(v.uns)
	den := new(big.Float).SetPrec(prec).SetInt(pow10(v.scale))
	return num.Quo(num, den)
}

// expWiden returns the bits the exponential of the argument costs, since the
// result carries about 0.43 decimal digits of its own for each unit of it.
func expWiden(v value) uint {
	n := v.integer()
	if !n.IsInt64() {
		return uint(maxDigits)
	}
	units := min(abs64(n.Int64()), maxBesselArg)
	return uint(float64(units) * 1.5)
}

// result truncates a working value to the current scale, which is the scale
// the specification gives the results of the library.
func (in *interp) result(f *big.Float) (value, error) {
	if f.IsInf() {
		return value{}, runtimeErrf("result out of range")
	}
	r, _ := f.Rat(nil)
	if r == nil {
		return zeroVal(in.scale), nil
	}
	uns := new(big.Int).Mul(r.Num(), pow10(in.scale))
	uns.Quo(uns, r.Denom())
	return boundedVal(uns, in.scale, maxDigits)
}

// twoAtanh returns 2*atanh(y), the series the logarithm is built from.
func twoAtanh(prec uint, y *big.Float) *big.Float {
	a := newAcc(prec)
	y2 := fmul(prec, y, y)
	pow := fcopy(prec, y)
	for k := 0; ; k++ {
		t := fdiv(prec, pow, fi(prec, int64(2*k+1)))
		more := a.add(t)
		if !more {
			break
		}
		pow = fmul(prec, pow, y2)
	}
	return fmul(prec, a.total, fi(prec, 2))
}

// atanSeries returns the arctangent of an argument small enough for the
// series to converge, which the caller keeps below one.
func atanSeries(prec uint, x *big.Float) (*big.Float, error) {
	a := newAcc(prec)
	x2 := fmul(prec, x, x)
	pow := fcopy(prec, x)
	for k := 0; ; k++ {
		t := fdiv(prec, pow, fi(prec, int64(2*k+1)))
		if k%2 == 1 {
			t = fneg(t)
		}
		more := a.add(t)
		if !more {
			break
		}
		pow = fmul(prec, pow, x2)
	}
	if !a.ok {
		return nil, errNoLimit
	}
	return a.total, nil
}

// machinPi returns pi, from the Machin formula whose two arguments are small
// enough for the arctangent series to converge quickly.
func machinPi(prec uint, e *env) (*big.Float, error) {
	a, err := atanSeries(prec, e.frac(1, 5))
	if err != nil {
		return nil, err
	}
	b, err := atanSeries(prec, e.frac(1, 239))
	if err != nil {
		return nil, err
	}
	return fsub(prec, fmul(prec, a, fi(prec, 16)), fmul(prec, b, fi(prec, 4))), nil
}

// ln returns the natural logarithm of x.
func (e *env) ln(x *big.Float) (*big.Float, error) {
	if x.Sign() <= 0 {
		return nil, runtimeErrf("logarithm of a non-positive number")
	}
	mant := new(big.Float).SetPrec(e.prec)
	exp := x.MantExp(mant)
	// Move the mantissa to [1,2) so that the atanh argument stays below a
	// third, then fold the exponent back in through ln(2).
	mant = fmul(e.prec, mant, fi(e.prec, 2))
	exp--
	num := fsub(e.prec, mant, e.one)
	den := fadd(e.prec, mant, e.one)
	s := twoAtanh(e.prec, fdiv(e.prec, num, den))
	if exp != 0 {
		s = fadd(e.prec, s, fmul(e.prec, e.ln2, fi(e.prec, int64(exp))))
	}
	return s, nil
}

// exp returns e raised to x.
func (e *env) exp(x *big.Float) (*big.Float, error) {
	q := fdiv(e.prec, x, e.ln2)
	k, _ := q.Int(nil)
	if k == nil {
		return nil, runtimeErrf("result out of range")
	}
	if !k.IsInt64() || k.BitLen() > 22 {
		return nil, runtimeErrf("result out of range")
	}
	r := fsub(e.prec, x, fmul(e.prec, e.ln2, new(big.Float).SetPrec(e.prec).SetInt(k)))
	a := newAcc(e.prec)
	term := fi(e.prec, 1)
	for {
		more := a.add(term)
		if !more {
			break
		}
		term = fdiv(e.prec, fmul(e.prec, term, r), fi(e.prec, int64(a.k)))
	}
	if !a.ok {
		return nil, errNoLimit
	}
	a.total.SetMantExp(a.total, int(k.Int64()))
	return a.total, nil
}

// sin returns the sine of x, in radians.
func (e *env) sin(x *big.Float) (*big.Float, error) {
	q := fdiv(e.prec, x, e.pi)
	n, _ := roundNear(q)
	if n == nil {
		n = big.NewInt(0)
	}
	r := fsub(e.prec, x, fmul(e.prec, e.pi, new(big.Float).SetPrec(e.prec).SetInt(n)))
	a := newAcc(e.prec)
	term := fcopy(e.prec, r)
	r2 := fmul(e.prec, r, r)
	for k := 0; ; k++ {
		more := a.add(term)
		if !more {
			break
		}
		term = fneg(fdiv(e.prec, fmul(e.prec, term, r2), fi(e.prec, int64((2*k+2)*(2*k+3)))))
	}
	if !a.ok {
		return nil, errNoLimit
	}
	if n.Bit(0) == 1 {
		a.total.Neg(a.total)
	}
	return a.total, nil
}

// cos returns the cosine of x, in radians.
func (e *env) cos(x *big.Float) (*big.Float, error) {
	shift := fadd(e.prec, x, fdiv(e.prec, e.pi, fi(e.prec, 2)))
	return e.sin(shift)
}

// atan returns the arctangent of x, in radians. The argument is brought below
// a half with the double angle identity, which halves it each time.
func (e *env) atan(x *big.Float) (*big.Float, error) {
	sign := 1
	if x.Sign() < 0 {
		sign = -1
		x = fneg(x)
	}
	half := fdiv(e.prec, e.one, fi(e.prec, 2))
	doubles := 0
	for x.Cmp(half) > 0 {
		root := fadd(e.prec, fmul(e.prec, x, x), e.one)
		root.Sqrt(root)
		x = fdiv(e.prec, x, fadd(e.prec, root, e.one))
		doubles++
		if doubles > int(e.prec) {
			return nil, errNoLimit
		}
	}
	a, err := atanSeries(e.prec, x)
	if err != nil {
		return nil, err
	}
	a.SetMantExp(a, doubles)
	if sign < 0 {
		a.Neg(a)
	}
	return a, nil
}

// bessel returns the Bessel function of the first kind of integer order. A
// negative order is the function of the magnitude, with the sign of J[-n] on
// odd orders.
func (e *env) bessel(order int64, x *big.Float) (*big.Float, error) {
	neg := order < 0
	if neg {
		order = -order
	}
	a := newAcc(e.prec)
	half := fdiv(e.prec, x, fi(e.prec, 2))
	term := fpow(half, order)
	term = fdiv(e.prec, term, fpowInt(e.prec, order))
	half2 := fmul(e.prec, half, half)
	for k := int64(1); ; k++ {
		more := a.add(term)
		if !more {
			break
		}
		// Each term follows from the previous one by -(x/2)^2 / k(k+n).
		den := fmul(e.prec, fi(e.prec, k), fi(e.prec, k+order))
		term = fneg(fdiv(e.prec, fmul(e.prec, term, half2), den))
	}
	if !a.ok {
		return nil, errNoLimit
	}
	if neg && order%2 == 1 {
		a.total.Neg(a.total)
	}
	return a.total, nil
}

// fpow raises a to a non-negative integer power.
func fpow(x *big.Float, n int64) *big.Float {
	out := fi(x.Prec(), 1)
	for range n {
		out = fmul(x.Prec(), out, x)
	}
	return out
}

// fpowInt returns n! at the given precision.
func fpowInt(prec uint, n int64) *big.Float {
	out := fi(prec, 1)
	for i := int64(2); i <= n; i++ {
		out = fmul(prec, out, fi(prec, i))
	}
	return out
}

// roundNear returns the nearest integer to x, rounding the halves away from
// zero.
func roundNear(x *big.Float) (*big.Int, big.Accuracy) {
	shifted := new(big.Float).SetPrec(x.Prec()).Add(x, halfSign(x))
	n, acc := shifted.Int(nil)
	return n, acc
}

// halfSign returns plus or minus a half, matching the sign of x.
func halfSign(x *big.Float) *big.Float {
	h := new(big.Float).SetPrec(x.Prec()).SetMantExp(fi(x.Prec(), 1), -1)
	if x.Sign() < 0 {
		return fneg(h)
	}
	return h
}

// The entry points of the library, each of which keeps the scale register
// alone and returns its result at the scale it held on entry.

func mathSine(in *interp, args []value) (value, error) {
	prec := in.work() + widen(args[0])
	e, err := newEnv(prec)
	if err != nil {
		return value{}, err
	}
	f, err := e.sin(args[0].float(prec))
	if err != nil {
		return value{}, err
	}
	return in.result(f)
}

func mathCosine(in *interp, args []value) (value, error) {
	prec := in.work() + widen(args[0])
	e, err := newEnv(prec)
	if err != nil {
		return value{}, err
	}
	f, err := e.cos(args[0].float(prec))
	if err != nil {
		return value{}, err
	}
	return in.result(f)
}

func mathAtan(in *interp, args []value) (value, error) {
	e, err := newEnv(in.work())
	if err != nil {
		return value{}, err
	}
	f, err := e.atan(args[0].float(e.prec))
	if err != nil {
		return value{}, err
	}
	return in.result(f)
}

func mathLog(in *interp, args []value) (value, error) {
	e, err := newEnv(in.work())
	if err != nil {
		return value{}, err
	}
	f, err := e.ln(args[0].float(e.prec))
	if err != nil {
		return value{}, err
	}
	return in.result(f)
}

func mathExp(in *interp, args []value) (value, error) {
	e, err := newEnv(in.work() + expWiden(args[0]))
	if err != nil {
		return value{}, err
	}
	f, err := e.exp(args[0].float(e.prec))
	if err != nil {
		return value{}, err
	}
	return in.result(f)
}

func mathBessel(in *interp, args []value) (value, error) {
	order, err := intOf(args[0])
	if err != nil {
		return value{}, runtimeErrf("order of j must be an integer")
	}
	mag := new(big.Int).Abs(order)
	if !mag.IsInt64() || mag.Int64() > maxBesselArg {
		return value{}, runtimeErrf("order of j out of range")
	}
	n := order.Int64()
	x := args[1]
	size := x.integer()
	if !size.IsInt64() || abs64(size.Int64()) > maxBesselArg {
		return value{}, runtimeErrf("argument of j out of range")
	}
	// The series grows and then decays, so the working precision follows the
	// size of the argument.
	prec := in.work() + uint(abs64(size.Int64()))*4
	e, err := newEnv(prec)
	if err != nil {
		return value{}, err
	}
	f, err := e.bessel(n, x.float(prec))
	if err != nil {
		return value{}, err
	}
	return in.result(f)
}

func abs64(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// mathLibrary lists the functions the -l option defines, each with the number
// of arguments it takes.
var mathLibrary = []struct {
	name  byte
	nargs int
	call  func(in *interp, args []value) (value, error)
}{
	{'s', 1, mathSine},
	{'c', 1, mathCosine},
	{'a', 1, mathAtan},
	{'l', 1, mathLog},
	{'e', 1, mathExp},
	{'j', 2, mathBessel},
}

// enableMath defines the library functions and sets the scale the option
// asks for.
func (in *interp) enableMath() {
	in.scale = 20
	for _, lib := range mathLibrary {
		params := make([]param, lib.nargs)
		for i := range params {
			params[i] = param{name: 'x'}
		}
		in.define(lib.name, &function{params: params, builtin: lib.call})
	}
}
