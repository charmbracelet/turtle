package bc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math/big"
	"strconv"
	"strings"
)

// errStopped ends the reading of the inputs because a quit or a halt
// statement was reached, which is not a failure.
var errStopped = errors.New("stopped")

// array is a bc array, sparse because any index below the limit may be used.
type array struct{ elems map[int]value }

func newArray() *array { return &array{elems: map[int]value{}} }

func (a *array) get(i int) value {
	if v, ok := a.elems[i]; ok {
		return v
	}
	return zeroVal(0)
}

func (a *array) set(i int, v value) { a.elems[i] = v }

// clone copies the elements, which is how an array is passed by value.
func (a *array) clone() *array {
	b := newArray()
	maps.Copy(b.elems, a.elems)
	return b
}

// scope is one set of names: the globals, or the parameters and the automatic
// variables of a single function activation.
type scope struct {
	vars   map[byte]value
	arrays map[byte]*array
}

func newScope() scope {
	return scope{vars: map[byte]value{}, arrays: map[byte]*array{}}
}

// interp holds the state of one running program: the three registers, the
// names in scope, the defined functions and where the output goes.
type interp struct {
	ctx     context.Context
	out     io.Writer
	diag    io.Writer
	scale   int
	ibase   int
	obase   int
	globals scope
	frames  []scope
	funcs   map[byte]*function

	// label names the input being read, and line the line the statement
	// being executed started on. Both go into the diagnostics.
	label string
	line  int

	// recoverable asks for the errors to be reported and the run to go on
	// with the next line, as an interactive invocation should.
	recoverable bool
	calls       int
}

func newInterp(ctx context.Context, out, diag io.Writer) *interp {
	return &interp{
		ctx:     ctx,
		out:     out,
		diag:    diag,
		scale:   0,
		ibase:   10,
		obase:   10,
		globals: newScope(),
		funcs:   map[byte]*function{},
	}
}

func (in *interp) define(name byte, fn *function) { in.funcs[name] = fn }

func (in *interp) varScope(name byte) *scope {
	for i := len(in.frames) - 1; i >= 0; i-- {
		if _, ok := in.frames[i].vars[name]; ok {
			return &in.frames[i]
		}
	}
	return &in.globals
}

func (in *interp) arrayScope(name byte) *scope {
	for i := len(in.frames) - 1; i >= 0; i-- {
		if _, ok := in.frames[i].arrays[name]; ok {
			return &in.frames[i]
		}
	}
	return &in.globals
}

// readArray returns the elements named by a letter, with no new array stored
// when there is none yet.
func (in *interp) readArray(name byte) *array {
	if a, ok := in.arrayScope(name).arrays[name]; ok {
		return a
	}
	return nil
}

func (in *interp) writeArray(name byte) *array {
	sc := in.arrayScope(name)
	a, ok := sc.arrays[name]
	if !ok {
		a = newArray()
		sc.arrays[name] = a
	}
	return a
}

func (in *interp) regValue(r register) int {
	switch r {
	case regIbase:
		return in.ibase
	case regObase:
		return in.obase
	}
	return in.scale
}

// setReg stores a register, truncating the value to an integer and refusing
// the ones outside the range the register may hold.
func (in *interp) setReg(r register, n *big.Int) error {
	if !n.IsInt64() {
		return runtimeErrf("value out of range for register")
	}
	x := n.Int64()
	switch r {
	case regIbase:
		if x < 2 || x > 16 {
			return runtimeErrf("ibase out of range [2,16]")
		}
		in.ibase = int(x)
	case regObase:
		if x < 2 || x > maxBase {
			return runtimeErrf("obase out of range [2,%d]", maxBase)
		}
		in.obase = int(x)
	default:
		if x < 0 || x > maxScale {
			return runtimeErrf("scale out of range [0,%d]", maxScale)
		}
		in.scale = int(x)
	}
	return nil
}

func (in *interp) write(s string) error {
	_, err := io.WriteString(in.out, s)
	return err
}

// writeValue writes a number in the output base, streaming it across the
// wrapped lines of a very large value.
func (in *interp) writeValue(v value) error {
	nw := &numberWriter{ctx: in.ctx, w: in.out}
	if err := v.emit(in.obase, nw.write); err != nil {
		return err
	}
	nw.newline()
	return nw.flush()
}

// run reads and executes a whole input, one statement at a time, so that the
// output of each line comes out before the next one is read. It returns the
// exit status the language asked for, and an error only when the input or the
// output itself failed.
func (in *interp) run(r io.Reader) (int, error) {
	p := newParser(in, r)
	for {
		if err := in.ctx.Err(); err != nil {
			return 0, err
		}
		p.skipSeparators()
		if p.cur.kind == tokEOF {
			return 0, p.lex.err
		}
		err := in.stray(p.item())
		if p.lex.err != nil {
			return 0, p.lex.err
		}
		switch {
		case err == nil:
		case errors.Is(err, errQuit), errors.Is(err, errHalt):
			return 0, errStopped
		case in.fatal(err):
			return 0, err
		default:
			in.report(err)
			if !in.recoverable {
				return status(err), nil
			}
			p.sync()
		}
	}
}

// stray turns a break or a continue which escaped its loop, and a return
// which escaped its function, into the diagnostic they deserve.
func (in *interp) stray(err error) error {
	switch {
	case errors.Is(err, errBreak):
		return runtimeErrf("break statement outside a loop")
	case errors.Is(err, errContinue):
		return runtimeErrf("continue statement outside a loop")
	case errors.Is(err, errQuit), errors.Is(err, errHalt):
		return err
	}
	if _, ok := errors.AsType[*returnErr](err); ok {
		return runtimeErrf("return statement outside a function")
	}
	return err
}

// fatal reports whether the failure came from the input or the output, which
// no recovering can work around.
func (in *interp) fatal(err error) bool {
	var syntax *syntaxError
	var math *runtimeError
	return !errors.As(err, &syntax) && !errors.As(err, &math)
}

func status(err error) int {
	if _, ok := errors.AsType[*syntaxError](err); ok {
		return 2
	}
	return 1
}

func (in *interp) report(err error) {
	if in.diag == nil {
		return
	}
	line := in.line
	var syntax *syntaxError
	if errors.As(err, &syntax) && syntax.Line > 0 {
		line = syntax.Line
	}
	fmt.Fprintf(in.diag, "bc: %s %d: %v\n", in.label, line, err)
}

type argValue struct {
	v value
	a *array
}

// activate runs a user-defined function with its arguments bound, and
// returns the value its body asked for.
func (in *interp) activate(fn *function, args []argValue) (value, error) {
	if in.calls >= maxDepth {
		return value{}, runtimeErrf("function calls nested too deep")
	}
	in.calls++
	defer func() { in.calls-- }()

	frame := newScope()
	for i, p := range fn.params {
		arg := args[i]
		if p.array {
			if arg.a == nil {
				return value{}, runtimeErrf("parameter %c needs an array", p.name)
			}
			frame.arrays[p.name] = arg.a.clone()
			continue
		}
		frame.vars[p.name] = arg.v
	}
	for _, p := range fn.autos {
		if p.array {
			frame.arrays[p.name] = newArray()
			continue
		}
		frame.vars[p.name] = zeroVal(0)
	}
	in.frames = append(in.frames, frame)
	defer func() { in.frames = in.frames[:len(in.frames)-1] }()

	if err := in.execAll(fn.body); err != nil {
		if ret, ok := errors.AsType[*returnErr](err); ok {
			return ret.v, nil
		}
		return value{}, in.stray(err)
	}
	return zeroVal(0), nil
}

func (in *interp) execAll(list []stmt) error {
	for _, s := range list {
		if err := in.ctx.Err(); err != nil {
			return err
		}
		if err := s.exec(in); err != nil {
			return err
		}
	}
	return nil
}

// loopBody runs the body of a loop, reporting whether the loop goes on: a
// break ends it, a continue ends only the iteration.
func loopBody(body stmt, in *interp) (bool, error) {
	err := body.exec(in)
	switch {
	case errors.Is(err, errBreak):
		return false, nil
	case errors.Is(err, errContinue):
		return true, nil
	case err != nil:
		return false, err
	}
	return true, nil
}

// truth reports whether a value stands for true, which any non-zero one does.
func truth(v value) bool { return !v.isZero() }

// numNode evaluates to the constant read in the current input base.
func (n *numNode) eval(in *interp) (value, error) {
	v, err := n.lit.value(in.ibase)
	if err != nil {
		return value{}, err
	}
	return v, nil
}

func (v *varNode) eval(in *interp) (value, error) { return v.get(in) }

func (v *varNode) get(in *interp) (value, error) {
	if val, ok := in.varScope(v.name).vars[v.name]; ok {
		return val, nil
	}
	return zeroVal(0), nil
}

func (v *varNode) put(in *interp, val value) error {
	in.varScope(v.name).vars[v.name] = val
	return nil
}

func (v *varNode) bind(in *interp) (lvalue, error) { return v, nil }

// arrayCell is a bound array element, with the index evaluated once.
type arrayCell struct {
	name  byte
	index int
}

func (c *arrayCell) get(in *interp) (value, error) {
	a := in.readArray(c.name)
	if a == nil {
		return zeroVal(0), nil
	}
	return a.get(c.index), nil
}

func (c *arrayCell) put(in *interp, v value) error {
	in.writeArray(c.name).set(c.index, v)
	return nil
}

func (a *arrayNode) eval(in *interp) (value, error) {
	lv, err := a.bind(in)
	if err != nil {
		return value{}, err
	}
	return lv.get(in)
}

func (a *arrayNode) bind(in *interp) (lvalue, error) {
	idx, err := a.index.eval(in)
	if err != nil {
		return nil, err
	}
	n := idx.integer()
	if n.Sign() < 0 {
		return nil, runtimeErrf("negative array subscript")
	}
	if !n.IsInt64() || n.Int64() >= maxDim {
		return nil, runtimeErrf("array subscript too large")
	}
	return &arrayCell{name: a.name, index: int(n.Int64())}, nil
}

func (r *regNode) eval(in *interp) (value, error) { return r.get(in) }

func (r *regNode) get(in *interp) (value, error) {
	return intVal(in.regValue(r.reg)), nil
}

func (r *regNode) put(in *interp, v value) error {
	return in.setReg(r.reg, v.integer())
}

func (r *regNode) bind(in *interp) (lvalue, error) { return r, nil }

func (n *negNode) eval(in *interp) (value, error) {
	v, err := n.x.eval(in)
	if err != nil {
		return value{}, err
	}
	return v.neg(), nil
}

func (n *parenNode) eval(in *interp) (value, error) { return n.x.eval(in) }

func (n *lengthNode) eval(in *interp) (value, error) {
	v, err := n.x.eval(in)
	if err != nil {
		return value{}, err
	}
	return intVal(v.digits()), nil
}

func (n *sqrtNode) eval(in *interp) (value, error) {
	v, err := n.x.eval(in)
	if err != nil {
		return value{}, err
	}
	return sqrt(v, in.scale)
}

func (n *scaleNode) eval(in *interp) (value, error) {
	v, err := n.x.eval(in)
	if err != nil {
		return value{}, err
	}
	return intVal(v.scale), nil
}

// binNode evaluates one of the arithmetic operators or one of the
// comparisons, each of which yields one or zero.
func (n *binNode) eval(in *interp) (value, error) {
	x, err := n.x.eval(in)
	if err != nil {
		return value{}, err
	}
	y, err := n.y.eval(in)
	if err != nil {
		return value{}, err
	}
	return in.apply(n.op, x, y)
}

// apply computes one binary operator at the current scale.
func (in *interp) apply(op opKind, x, y value) (value, error) {
	switch op {
	case opAdd:
		return add(x, y)
	case opSub:
		return sub(x, y)
	case opMul:
		return mul(x, y, in.scale)
	case opDiv:
		return quo(x, y, in.scale)
	case opMod:
		return rem(x, y, in.scale)
	case opPow:
		return pow(x, y, in.scale)
	}
	c := x.cmp(y)
	switch op {
	case opEq:
		return intVal(boolToInt(c == 0)), nil
	case opNe:
		return intVal(boolToInt(c != 0)), nil
	case opLt:
		return intVal(boolToInt(c < 0)), nil
	case opLe:
		return intVal(boolToInt(c <= 0)), nil
	case opGt:
		return intVal(boolToInt(c > 0)), nil
	}
	return intVal(boolToInt(c >= 0)), nil
}

// assignOp names the arithmetic operator of a compound assignment.
func assignOp(ch byte) (opKind, bool) {
	switch ch {
	case '+':
		return opAdd, true
	case '-':
		return opSub, true
	case '*':
		return opMul, true
	case '/':
		return opDiv, true
	case '%':
		return opMod, true
	case '^':
		return opPow, true
	}
	return opAdd, false
}

func (n *assignNode) eval(in *interp) (value, error) {
	target, err := n.target.bind(in)
	if err != nil {
		return value{}, err
	}
	rhs, err := n.x.eval(in)
	if err != nil {
		return value{}, err
	}
	v := rhs
	if op, ok := assignOp(n.op); n.op != '=' && ok {
		cur, err := target.get(in)
		if err != nil {
			return value{}, err
		}
		v, err = in.apply(op, cur, rhs)
		if err != nil {
			return value{}, err
		}
	}
	if err := target.put(in, v); err != nil {
		return value{}, err
	}
	return v, nil
}

func (n *incrNode) eval(in *interp) (value, error) {
	target, err := n.target.bind(in)
	if err != nil {
		return value{}, err
	}
	cur, err := target.get(in)
	if err != nil {
		return value{}, err
	}
	step := cur.subOne()
	if n.up {
		step = cur.addOne()
	}
	next, err := boundedVal(step.uns, step.scale, maxDigits)
	if err != nil {
		return value{}, err
	}
	if err := target.put(in, next); err != nil {
		return value{}, err
	}
	if n.pre {
		return next, nil
	}
	return cur, nil
}

func (n *argNode) eval(in *interp) (argValue, error) {
	if n.array {
		a := in.readArray(n.name)
		if a == nil {
			return argValue{a: newArray()}, nil
		}
		return argValue{a: a}, nil
	}
	v, err := n.x.eval(in)
	return argValue{v: v}, err
}

// callNode looks the function up by its letter, which the three kinds of
// identifiers share, and runs it with the arguments passed by value.
func (n *callNode) eval(in *interp) (value, error) {
	fn, ok := in.funcs[n.name]
	if !ok {
		return value{}, runtimeErrf("%c is not a function", n.name)
	}
	if len(n.args) != len(fn.params) {
		return value{}, runtimeErrf("wrong number of parameters to %c: need %d, have %d",
			n.name, len(fn.params), len(n.args))
	}
	args := make([]argValue, len(n.args))
	for i, a := range n.args {
		arg, err := a.eval(in)
		if err != nil {
			return value{}, err
		}
		args[i] = arg
	}
	if fn.builtin != nil {
		vals := make([]value, len(args))
		for i, arg := range args {
			vals[i] = arg.v
		}
		return fn.builtin(in, vals)
	}
	return in.activate(fn, args)
}

func (s *exprStmt) exec(in *interp) error {
	v, err := s.x.eval(in)
	if err != nil {
		return err
	}
	if !s.show {
		return nil
	}
	return in.writeValue(v)
}

func (s *strStmt) exec(in *interp) error { return in.write(s.text) }

func (s *blockStmt) exec(in *interp) error { return in.execAll(s.list) }

func (s *ifStmt) exec(in *interp) error {
	cond, err := s.cond.eval(in)
	if err != nil {
		return err
	}
	if truth(cond) {
		return s.then.exec(in)
	}
	if s.hasElse {
		return s.els.exec(in)
	}
	return nil
}

func (s *whileStmt) exec(in *interp) error {
	for {
		if err := in.ctx.Err(); err != nil {
			return err
		}
		cond, err := s.cond.eval(in)
		if err != nil {
			return err
		}
		if !truth(cond) {
			return nil
		}
		more, err := loopBody(s.body, in)
		if err != nil || !more {
			return err
		}
	}
}

// exec runs the for statement the way the specification describes it, as a
// while with the two extra expressions, except that a continue still runs the
// last expression, as the historical bc does.
func (s *forStmt) exec(in *interp) error {
	if s.init != nil {
		if _, err := s.init.eval(in); err != nil {
			return err
		}
	}
	for {
		if err := in.ctx.Err(); err != nil {
			return err
		}
		if s.cond != nil {
			cond, err := s.cond.eval(in)
			if err != nil {
				return err
			}
			if !truth(cond) {
				return nil
			}
		}
		err := s.body.exec(in)
		switch {
		case errors.Is(err, errBreak):
			return nil
		case err != nil && !errors.Is(err, errContinue):
			return err
		}
		if s.post != nil {
			if _, err := s.post.eval(in); err != nil {
				return err
			}
		}
	}
}

func (s *breakStmt) exec(in *interp) error { return errBreak }

func (s *continueStmt) exec(in *interp) error { return errContinue }

func (s *returnStmt) exec(in *interp) error {
	if !s.value {
		return &returnErr{v: zeroVal(0)}
	}
	v, err := s.x.eval(in)
	if err != nil {
		return err
	}
	return &returnErr{v: v}
}

func (s *printStmt) exec(in *interp) error {
	for _, item := range s.items {
		if item.isText {
			if err := in.write(unescape(item.text)); err != nil {
				return err
			}
			continue
		}
		v, err := item.x.eval(in)
		if err != nil {
			return err
		}
		if err := in.write(v.text(in.obase)); err != nil {
			return err
		}
	}
	return nil
}

// unescape turns the escape sequences of a print string into the characters
// they name, leaving any other backslash as it is.
func unescape(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	b := new(strings.Builder)
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'e':
			b.WriteByte(27)
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		case '\\', '"':
			b.WriteByte(s[i])
		case '\n':
			// A continued line keeps its newline, as the lexer stored it.
			b.WriteString("\\\n")
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func (s *haltStmt) exec(in *interp) error { return errHalt }

func (s *limitsStmt) exec(in *interp) error {
	return in.write(in.limits())
}

// limits renders the limits of this implementation, which the GNU print of
// the same name shows.
func (in *interp) limits() string {
	rows := []struct {
		name  string
		value int
	}{
		{"BC_BASE_MAX", maxBase},
		{"BC_DIM_MAX", maxDim},
		{"BC_SCALE_MAX", maxScale},
		{"BC_STRING_MAX", maxString},
		{"MAX EXPONENT", maxExp},
		{"NUMBER OF DIGITS", maxDigits},
		{"NUMBER TEXT MAX", maxNumberText},
	}
	b := new(strings.Builder)
	for _, row := range rows {
		fmt.Fprintf(b, "%-16s = %s\n", row.name, strconv.Itoa(row.value))
	}
	return b.String()
}
