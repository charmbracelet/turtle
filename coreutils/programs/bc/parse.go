package bc

import (
	"errors"
	"fmt"
	"io"
)

// The control flow signals, which travel as errors because the language
// needs to unwind out of arbitrarily nested statements.
var (
	errBreak    = errors.New("break")
	errContinue = errors.New("continue")
	errQuit     = errors.New("quit")
	errHalt     = errors.New("halt")
)

// maxDepth caps how deeply the parser and the interpreter nest, which keeps
// pathological input from exhausting the stack.
const maxDepth = 500

// syntaxError is an invalid program, reported with the line it was found on.
type syntaxError struct {
	Line int
	Msg  string
}

func (e *syntaxError) Error() string { return e.Msg }

// runtimeError is a failure of an otherwise valid program, such as a divide
// by zero or a register set out of its range.
type runtimeError struct{ Msg string }

func (e *runtimeError) Error() string { return e.Msg }

func runtimeErrf(format string, args ...any) error {
	return &runtimeError{Msg: fmt.Sprintf(format, args...)}
}

// returnErr carries the value of a return statement out of a function body.
type returnErr struct{ v value }

func (e *returnErr) Error() string { return "return" }

// expr is a bc expression node.
type expr interface {
	eval(in *interp) (value, error)
}

// lvalue is a place a value can be read from and written to.
type lvalue interface {
	get(in *interp) (value, error)
	put(in *interp, v value) error
}

// place is an expression naming such a place: a variable, an array element or
// one of the three registers.
type place interface {
	expr
	bind(in *interp) (lvalue, error)
}

// opKind enumerates the binary operators.
type opKind int

const (
	opAdd opKind = iota
	opSub
	opMul
	opDiv
	opMod
	opPow
	opEq
	opNe
	opLt
	opLe
	opGt
	opGe
)

// rel reports whether the operator is one of the comparisons, which POSIX
// allows only as the object of an if, a while or a for.
func (op opKind) rel() bool { return op >= opEq }

type numNode struct{ lit numLit }

type varNode struct{ name byte }

type arrayNode struct {
	name  byte
	index expr
}

type regNode struct{ reg register }

type negNode struct{ x expr }

type binNode struct {
	op   opKind
	x, y expr
}

// assignNode is an assignment, plain or with one of the arithmetic operators.
type assignNode struct {
	target place
	op     byte
	x      expr
}

// incrNode is a prefix or a postfix increment or decrement.
type incrNode struct {
	target place
	up     bool
	pre    bool
}

type callNode struct {
	name byte
	args []argNode
}

// argNode is one argument of a call: an expression, or a whole array named by
// its letter alone.
type argNode struct {
	name  byte
	array bool
	x     expr
}

// lengthNode, sqrtNode and scaleNode are the three built-in functions the
// grammar holds out as expressions of their own.
type (
	lengthNode struct{ x expr }
	sqrtNode   struct{ x expr }
	scaleNode  struct{ x expr }
)

// parenNode is a parenthesized expression, which keeps an assignment inside
// it from silencing the printing of the statement it belongs to.
type parenNode struct{ x expr }

// stmt is a bc statement node.
type stmt interface {
	exec(in *interp) error
}

// exprStmt is an expression used as a statement, which prints its value
// unless the statement is an assignment.
type exprStmt struct {
	x    expr
	show bool
}

type strStmt struct{ text string }

type blockStmt struct{ list []stmt }

// ifStmt, whileStmt and forStmt are the three control flow statements.
type ifStmt struct {
	cond    expr
	then    stmt
	els     stmt
	hasElse bool
}
type whileStmt struct {
	cond expr
	body stmt
}
type forStmt struct {
	init expr
	cond expr
	post expr
	body stmt
}

type (
	breakStmt    struct{}
	continueStmt struct{}
)

// returnStmt ends a function, with or without a value.
type returnStmt struct {
	x     expr
	value bool
}

// haltStmt is the GNU halt statement, ending the run where it is reached.
type haltStmt struct{}

// printStmt is the GNU print statement, writing its list without newlines.
type printStmt struct{ items []printItem }

// printItem is one element of a print list: a string or an expression.
type printItem struct {
	text   string
	isText bool
	x      expr
}

type limitsStmt struct{}

type param struct {
	name  byte
	array bool
}

type function struct {
	params  []param
	autos   []param
	body    []stmt
	builtin func(in *interp, args []value) (value, error)
}

// parser reads the statements and the function definitions of one input,
// handing each statement over to the interpreter as soon as it is complete.
type parser struct {
	lex   *lexer
	cur   token
	in    *interp
	depth int
}

func newParser(in *interp, r io.Reader) *parser {
	p := &parser{lex: newLexer(in.ctx, r), in: in}
	p.advance()
	return p
}

func (p *parser) advance() { p.cur = p.lex.next() }

// unexpected builds the diagnostic for a token that cannot start or continue
// what the grammar asks for.
func (p *parser) unexpected() error {
	msg := "syntax error, unexpected " + p.cur.show()
	if p.cur.kind == tokBad {
		msg = "syntax error, " + p.cur.text
	}
	return &syntaxError{Line: p.cur.line, Msg: msg}
}

// expect consumes the delimiter ch, failing when a different one is there.
func (p *parser) expect(ch byte) error {
	if !p.cur.sign(ch) {
		return p.unexpected()
	}
	p.advance()
	return nil
}

// skipSeparators consumes the semicolons and the newlines at the point the
// parser stands on.
func (p *parser) skipSeparators() {
	for p.cur.kind == tokNewline || p.cur.sign(';') {
		p.advance()
	}
}

// sync skips the rest of the line, which is how far an interactive run
// recovers from an error.
func (p *parser) sync() {
	for p.cur.kind != tokNewline && p.cur.kind != tokEOF {
		p.advance()
	}
}

// item parses and runs one input item: a function definition, or the
// semicolon separated statements of a single line.
func (p *parser) item() error {
	if p.cur.isKeyword(kwDefine) {
		return p.definition()
	}
	for {
		line := p.cur.line
		s, err := p.statement()
		if err != nil {
			return err
		}
		if s != nil {
			p.in.line = line
			if err := s.exec(p.in); err != nil {
				return err
			}
		}
		if p.cur.sign(';') {
			p.advance()
			continue
		}
		break
	}
	switch p.cur.kind {
	case tokNewline:
		p.advance()
		return nil
	case tokEOF:
		return nil
	}
	return p.unexpected()
}

// definition parses a function definition and registers it, replacing any
// definition the same letter already had.
func (p *parser) definition() error {
	p.advance()
	if p.cur.kind != tokLetter {
		return p.unexpected()
	}
	name := p.cur.text[0]
	p.advance()
	if err := p.expect('('); err != nil {
		return err
	}
	params, err := p.paramList()
	if err != nil {
		return err
	}
	fn := &function{params: params}
	if err := p.expect(')'); err != nil {
		return err
	}
	for p.cur.kind == tokNewline {
		p.advance()
	}
	if err := p.expect('{'); err != nil {
		return err
	}
	p.skipSeparators()
	if p.cur.isKeyword(kwAuto) {
		p.advance()
		autos, err := p.paramList()
		if err != nil {
			return err
		}
		fn.autos = autos
		if p.cur.kind != tokNewline && !p.cur.sign(';') {
			return p.unexpected()
		}
		p.skipSeparators()
	}
	body, err := p.statementList('}')
	if err != nil {
		return err
	}
	fn.body = body
	p.in.define(name, fn)
	return nil
}

// paramList parses the comma separated letters of a definition or an auto
// list, each one naming a value or, with empty brackets, a whole array.
func (p *parser) paramList() ([]param, error) {
	var list []param
	for {
		if p.cur.kind == tokEOF || p.cur.kind == tokNewline {
			return list, p.unexpected()
		}
		if p.cur.kind != tokLetter {
			if len(list) == 0 {
				return nil, nil
			}
			return list, p.unexpected()
		}
		pa := param{name: p.cur.text[0]}
		p.advance()
		if p.cur.sign('[') {
			p.advance()
			if err := p.expect(']'); err != nil {
				return nil, err
			}
			pa.array = true
		}
		list = append(list, pa)
		if !p.cur.sign(',') {
			return list, nil
		}
		p.advance()
	}
}

// statementList parses statements until the closing delimiter, which is how
// a block and a function body end.
func (p *parser) statementList(close byte) ([]stmt, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, &syntaxError{Line: p.cur.line, Msg: "expression too deeply nested"}
	}
	var list []stmt
	for {
		p.skipSeparators()
		if p.cur.sign(close) {
			p.advance()
			return list, nil
		}
		if p.cur.kind == tokEOF {
			return nil, &syntaxError{Line: p.cur.line, Msg: "syntax error, unexpected end of input"}
		}
		s, err := p.statement()
		if err != nil {
			return nil, err
		}
		if s != nil {
			list = append(list, s)
		}
	}
}

// statement parses one statement of the grammar.
func (p *parser) statement() (stmt, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, &syntaxError{Line: p.cur.line, Msg: "expression too deeply nested"}
	}
	switch {
	case p.cur.kind == tokNewline, p.cur.sign(';'), p.cur.sign('}'):
		return nil, nil
	case p.cur.kind == tokBad:
		return nil, &syntaxError{Line: p.cur.line, Msg: "syntax error, " + p.cur.text}
	case p.cur.kind == tokString:
		s := &strStmt{text: p.cur.text}
		p.advance()
		return s, nil
	case p.cur.sign('{'):
		p.advance()
		list, err := p.statementList('}')
		return &blockStmt{list: list}, err
	case p.cur.isKeyword(kwIf):
		return p.ifStatement()
	case p.cur.isKeyword(kwWhile):
		return p.whileStatement()
	case p.cur.isKeyword(kwFor):
		return p.forStatement()
	case p.cur.isKeyword(kwReturn):
		return p.returnStatement()
	case p.cur.isKeyword(kwPrint):
		return p.printStatement()
	case p.cur.isKeyword(kwBreak):
		p.advance()
		return &breakStmt{}, nil
	case p.cur.isKeyword(kwContinue):
		p.advance()
		return &continueStmt{}, nil
	case p.cur.isKeyword(kwLimits):
		p.advance()
		return &limitsStmt{}, nil
	case p.cur.isKeyword(kwQuit):
		// quit stops the program where the statement occurs in the input,
		// whether or not it would have been executed.
		return nil, errQuit
	case p.cur.isKeyword(kwHalt):
		p.advance()
		return &haltStmt{}, nil
	case p.cur.isKeyword(kwDefine):
		return nil, &syntaxError{
			Line: p.cur.line,
			Msg:  "syntax error, function definition outside the top level",
		}
	case p.cur.isKeyword(kwAuto):
		return nil, &syntaxError{
			Line: p.cur.line,
			Msg:  "syntax error, auto statement outside a function definition",
		}
	case p.cur.isKeyword(kwElse):
		return nil, &syntaxError{Line: p.cur.line, Msg: "syntax error, unexpected else"}
	}
	x, err := p.expression()
	if err != nil {
		return nil, err
	}
	_, isAssign := x.(*assignNode)
	return &exprStmt{x: x, show: !isAssign}, nil
}

// condition parses the relation of an if, a while or a for, which the
// grammar keeps free of any surrounding parentheses check.
func (p *parser) condition() (expr, error) {
	if err := p.expect('('); err != nil {
		return nil, err
	}
	x, err := p.relation()
	if err != nil {
		return nil, err
	}
	if err := p.expect(')'); err != nil {
		return nil, err
	}
	return x, nil
}

func (p *parser) ifStatement() (stmt, error) {
	p.advance()
	cond, err := p.condition()
	if err != nil {
		return nil, err
	}
	then, err := p.statement()
	if err != nil {
		return nil, err
	}
	s := &ifStmt{cond: cond, then: then}
	// A GNU extension: the else branch may follow on a line of its own.
	if p.cur.isKeyword(kwElse) || (p.cur.kind == tokNewline && p.ahead().isKeyword(kwElse)) {
		for p.cur.kind == tokNewline {
			p.advance()
		}
		p.advance()
		els, err := p.statement()
		if err != nil {
			return nil, err
		}
		s.els = els
		s.hasElse = true
	}
	return s, nil
}

func (p *parser) whileStatement() (stmt, error) {
	p.advance()
	cond, err := p.condition()
	if err != nil {
		return nil, err
	}
	body, err := p.statement()
	if err != nil {
		return nil, err
	}
	return &whileStmt{cond: cond, body: body}, nil
}

func (p *parser) forStatement() (stmt, error) {
	p.advance()
	if err := p.expect('('); err != nil {
		return nil, err
	}
	s := &forStmt{}
	for i, part := range []*expr{&s.init, &s.cond, &s.post} {
		var x expr
		var err error
		switch {
		case p.cur.sign(';'), p.cur.sign(')') && i == 2:
		case part == &s.cond:
			x, err = p.relation()
		default:
			x, err = p.expression()
		}
		if err != nil {
			return nil, err
		}
		*part = x
		if i == 2 {
			break
		}
		if err := p.expect(';'); err != nil {
			return nil, err
		}
	}
	if err := p.expect(')'); err != nil {
		return nil, err
	}
	body, err := p.statement()
	if err != nil {
		return nil, err
	}
	s.body = body
	return s, nil
}

func (p *parser) returnStatement() (stmt, error) {
	p.advance()
	switch {
	case p.cur.sign('('):
		p.advance()
		if p.cur.sign(')') {
			p.advance()
			return &returnStmt{}, nil
		}
		x, err := p.expression()
		if err != nil {
			return nil, err
		}
		if err := p.expect(')'); err != nil {
			return nil, err
		}
		return &returnStmt{x: x, value: true}, nil
	case p.cur.kind == tokNewline, p.cur.sign(';'), p.cur.sign('}'), p.cur.kind == tokEOF:
		return &returnStmt{}, nil
	}
	x, err := p.expression()
	if err != nil {
		return nil, err
	}
	return &returnStmt{x: x, value: true}, nil
}

func (p *parser) printStatement() (stmt, error) {
	p.advance()
	s := &printStmt{}
	for {
		item, err := p.printItem()
		if err != nil {
			return nil, err
		}
		s.items = append(s.items, item)
		if !p.cur.sign(',') {
			return s, nil
		}
		p.advance()
		if p.cur.kind == tokNewline || p.cur.kind == tokEOF || p.cur.sign('}') {
			return s, nil
		}
	}
}

func (p *parser) printItem() (printItem, error) {
	if p.cur.kind == tokString {
		item := printItem{text: p.cur.text, isText: true}
		p.advance()
		return item, nil
	}
	x, err := p.expression()
	if err != nil {
		return printItem{}, err
	}
	return printItem{x: x}, nil
}

// mayPeek reports whether the parser can read past the token it stands on
// without waiting for more input, which an interactive run must never do.
func (p *parser) mayPeek() bool {
	return !p.in.recoverable || p.lex.buffered()
}

// ahead reports the token that follows the newlines after the current one,
// without consuming anything. An interactive run which has not read the next
// line yet reports the end of input, so that the statement is run at once.
func (p *parser) ahead() token {
	if !p.mayPeek() {
		return token{kind: tokEOF}
	}
	mark := p.lex.mark()
	defer p.lex.rewind(mark)
	t := p.lex.next()
	for t.kind == tokNewline && p.lex.err == nil && p.lex.stop == "" {
		t = p.lex.next()
	}
	return t
}

// expression parses an expression, which holds no comparison: the grammar
// keeps the relational operators to the conditions of if, while and for.
func (p *parser) expression() (expr, error) {
	return p.assignment()
}

// relation parses the relational expression of a condition.
func (p *parser) relation() (expr, error) {
	x, err := p.assignment()
	if err != nil {
		return nil, err
	}
	if p.cur.kind != tokRel {
		return x, nil
	}
	op := relOp(p.cur.text)
	p.advance()
	y, err := p.assignment()
	if err != nil {
		return nil, err
	}
	if p.cur.kind == tokRel {
		return nil, p.unexpected()
	}
	return &binNode{op: op, x: x, y: y}, nil
}

// relOp names the comparison operator the token text stands for.
func relOp(text string) opKind {
	switch text {
	case "==":
		return opEq
	case "!=":
		return opNe
	case "<":
		return opLt
	case "<=":
		return opLe
	case ">":
		return opGt
	}
	return opGe
}

// assignment parses the arithmetic levels and the assignment above them,
// which binds to the right and takes a named expression on its left. Its
// right side may hold a comparison, as the historical bc reads x = a < b.
func (p *parser) assignment() (expr, error) {
	x, err := p.additive()
	if err != nil {
		return nil, err
	}
	if p.cur.kind != tokAssign {
		return x, nil
	}
	target, ok := x.(place)
	if !ok {
		return nil, p.unexpected()
	}
	op := p.cur.ch
	p.advance()
	rhs, err := p.assignment()
	if err != nil {
		return nil, err
	}
	return &assignNode{target: target, op: op, x: rhs}, nil
}

func (p *parser) additive() (expr, error) {
	x, err := p.multiplicative()
	if err != nil {
		return nil, err
	}
	for p.cur.sign('+') || p.cur.sign('-') {
		op := opAdd
		if p.cur.sign('-') {
			op = opSub
		}
		p.advance()
		y, err := p.multiplicative()
		if err != nil {
			return nil, err
		}
		x = &binNode{op: op, x: x, y: y}
	}
	return x, nil
}

func (p *parser) multiplicative() (expr, error) {
	x, err := p.power()
	if err != nil {
		return nil, err
	}
	for p.cur.kind == tokMul {
		var op opKind
		switch p.cur.ch {
		case '*':
			op = opMul
		case '/':
			op = opDiv
		default:
			op = opMod
		}
		p.advance()
		y, err := p.power()
		if err != nil {
			return nil, err
		}
		x = &binNode{op: op, x: x, y: y}
	}
	return x, nil
}

func (p *parser) power() (expr, error) {
	x, err := p.unary()
	if err != nil {
		return nil, err
	}
	if !p.cur.sign('^') {
		return x, nil
	}
	p.advance()
	y, err := p.power()
	if err != nil {
		return nil, err
	}
	return &binNode{op: opPow, x: x, y: y}, nil
}

func (p *parser) unary() (expr, error) {
	switch {
	case p.cur.sign('-'):
		p.advance()
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &negNode{x: x}, nil
	case p.cur.kind == tokIncrDecr:
		up := p.cur.ch == '+'
		p.advance()
		target, err := p.named()
		if err != nil {
			return nil, err
		}
		return &incrNode{target: target, up: up, pre: true}, nil
	}
	return p.postfix()
}

// named parses the named expression a prefix increment or decrement acts on.
func (p *parser) named() (place, error) {
	switch {
	case p.cur.kind == tokLetter:
		name := p.cur.text[0]
		p.advance()
		if !p.cur.sign('[') {
			return &varNode{name: name}, nil
		}
		p.advance()
		index, err := p.expression()
		if err != nil {
			return nil, err
		}
		if err := p.expect(']'); err != nil {
			return nil, err
		}
		return &arrayNode{name: name, index: index}, nil
	case p.cur.kind == tokKeyword:
		if r, ok := p.cur.reg(); ok {
			p.advance()
			return &regNode{reg: r}, nil
		}
	}
	return nil, p.unexpected()
}

func (p *parser) postfix() (expr, error) {
	x, err := p.primary()
	if err != nil {
		return nil, err
	}
	if p.cur.kind != tokIncrDecr {
		return x, nil
	}
	target, ok := x.(place)
	if !ok {
		return nil, p.unexpected()
	}
	up := p.cur.ch == '+'
	p.advance()
	return &incrNode{target: target, up: up, pre: false}, nil
}

// primary parses the operands of the language: the constants, the named
// expressions, the function calls and the parenthesized expressions.
func (p *parser) primary() (expr, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, &syntaxError{Line: p.cur.line, Msg: "expression too deeply nested"}
	}
	switch p.cur.kind {
	case tokNumber:
		x := &numNode{lit: p.cur.num}
		p.advance()
		return x, nil
	case tokLetter:
		return p.letter()
	case tokPunct:
		if p.cur.sign('(') {
			p.advance()
			x, err := p.expression()
			if err != nil {
				return nil, err
			}
			if err := p.expect(')'); err != nil {
				return nil, err
			}
			return &parenNode{x: x}, nil
		}
		if p.cur.sign('-') {
			p.advance()
			x, err := p.unary()
			if err != nil {
				return nil, err
			}
			return &negNode{x: x}, nil
		}
	case tokKeyword:
		if r, ok := p.cur.reg(); ok {
			p.advance()
			if p.cur.sign('(') && r == regScale {
				return p.builtinScale()
			}
			return &regNode{reg: r}, nil
		}
		if p.cur.isKeyword(kwLength) {
			p.advance()
			x, err := p.builtinArg()
			if err != nil {
				return nil, err
			}
			return &lengthNode{x: x}, nil
		}
		if p.cur.isKeyword(kwSqrt) {
			p.advance()
			x, err := p.builtinArg()
			if err != nil {
				return nil, err
			}
			return &sqrtNode{x: x}, nil
		}
	}
	return nil, p.unexpected()
}

// builtinArg parses the single parenthesized expression of a built-in.
func (p *parser) builtinArg() (expr, error) {
	if err := p.expect('('); err != nil {
		return nil, err
	}
	x, err := p.expression()
	if err != nil {
		return nil, err
	}
	if err := p.expect(')'); err != nil {
		return nil, err
	}
	return x, nil
}

// builtinScale parses the scale function, which shares its token with the
// scale register.
func (p *parser) builtinScale() (expr, error) {
	p.advance()
	x, err := p.expression()
	if err != nil {
		return nil, err
	}
	if err := p.expect(')'); err != nil {
		return nil, err
	}
	return &scaleNode{x: x}, nil
}

// letter parses what follows a letter: a variable, an array reference, or a
// function call.
func (p *parser) letter() (expr, error) {
	name := p.cur.text[0]
	p.advance()
	switch {
	case p.cur.sign('['):
		p.advance()
		index, err := p.expression()
		if err != nil {
			return nil, err
		}
		if err := p.expect(']'); err != nil {
			return nil, err
		}
		return &arrayNode{name: name, index: index}, nil
	case p.cur.sign('('):
		return p.call(name)
	}
	return &varNode{name: name}, nil
}

// call parses the argument list of a function call.
func (p *parser) call(name byte) (expr, error) {
	p.advance()
	c := &callNode{name: name}
	for !p.cur.sign(')') {
		if p.cur.kind == tokEOF || p.cur.kind == tokBad {
			return nil, p.unexpected()
		}
		arg, err := p.argument()
		if err != nil {
			return nil, err
		}
		c.args = append(c.args, arg)
		if !p.cur.sign(',') {
			break
		}
		p.advance()
	}
	if err := p.expect(')'); err != nil {
		return nil, err
	}
	return c, nil
}

// argument parses one call argument: an expression, or a whole array named by
// its letter and empty brackets.
func (p *parser) argument() (argNode, error) {
	if p.cur.kind == tokLetter && p.mayPeek() {
		start := p.cur
		mark := p.lex.mark()
		name := start.text[0]
		p.advance()
		if p.cur.sign('[') {
			p.advance()
			if p.cur.sign(']') {
				p.advance()
				return argNode{name: name, array: true}, nil
			}
		}
		// Not a whole array: rewind and read the letter as the start of an
		// ordinary expression.
		p.lex.rewind(mark)
		p.cur = start
	}
	x, err := p.expression()
	if err != nil {
		return argNode{}, err
	}
	return argNode{x: x}, nil
}
