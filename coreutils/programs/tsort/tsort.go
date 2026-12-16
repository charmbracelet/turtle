// Package tsort implements the POSIX tsort utility.
//
// It reads pairs of tokens from a file or the standard input and writes a
// total order consistent with the partial order they describe to the
// standard output. A cycle is reported on the standard error, with the
// nodes in it, and the exit status is 1, or the number of cycles under -w.
package tsort

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/turtle/coreutils"

	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/input"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/stdopts"
)

// maxCycles caps the cycle count -w reports through the exit status, below
// the values the shell gives special meanings to, as POSIX advises.
const maxCycles = 124

// Prog is the tsort core utility.
type Prog struct {
	*coreutils.Runtime
}

// New returns a new Prog.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt}
}

// Run orders the items of the pairs in the given file, or in the standard
// input when there's none, and writes them to the standard output.
//
// Reading, and the sort itself when it runs long, are interrupted when ctx
// is done, and the context error is returned.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	if done, err := stdopts.Check(p.Runtime, "tsort", usage, optSet, args); done {
		return err
	}
	opts, operands, err := parseFlags(args)
	if err != nil {
		return stdopts.UsageError(p.Runtime, "tsort", err)
	}
	if len(operands) > 1 {
		stdopts.Errorf(p.Runtime, "tsort", "extra operand %s", quote(operands[1]))
		stdopts.TryHelp(p.Runtime, "tsort")
		return &coreutils.ExitError{Code: 2}
	}

	in := input.Input{Stdin: true}
	if len(operands) == 1 {
		if operands[0] == "" {
			stdopts.Errorf(p.Runtime, "tsort", "invalid zero-length file name")
			return &coreutils.ExitError{Code: 1}
		}
		in = input.New(operands[0])
	}

	out := output.Stdout(p.Runtime, "tsort")
	loops, err := p.order(ctx, in, out)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	p.reportLoops(out, in, loops)
	switch {
	case errors.As(err, new(*output.WriteError)):
	case err != nil:
		p.report(out, in, err)
		err = &coreutils.ExitError{Code: 1}
	case len(loops) > 0:
		code := 1
		if opts.count {
			code = min(len(loops), maxCycles)
		}
		err = &coreutils.ExitError{Code: code}
	}
	return out.Finish(1, err)
}

// order reads the whole input, sorts its graph to out and closes the input
// only then, as GNU does, so a close failure comes after the written output.
func (p *Prog) order(ctx context.Context, in input.Input, out *output.Writer) (loops [][]string, err error) {
	r, err := input.Open(p.Runtime, ctx, in)
	if err != nil {
		return nil, err
	}
	defer func() {
		if cerr := r.Close(); err == nil && ctx.Err() == nil && cerr != nil {
			err = cerr
		}
	}()
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, &readError{err: err}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tokens := tokenize(data)
	if len(tokens)%2 != 0 {
		return nil, &oddError{}
	}
	g := &graph{index: make(map[string]int)}
	for i := 0; i < len(tokens); i += 2 {
		g.addPair(tokens[i], tokens[i+1])
	}
	// The output is flushed before the input is closed, so a write error
	// wins over a close error.
	if loops, err = g.sort(ctx, out); err == nil {
		err = out.Flush()
	}
	return loops, err
}

// reportLoops reports the loops after the output written so far.
func (p *Prog) reportLoops(out *output.Writer, in input.Input, loops [][]string) {
	for _, loop := range loops {
		out.Errorf("%s: input contains a loop:", label(in))
		for _, name := range loop {
			out.Errorf("%s", name)
		}
	}
}

// report reports a failure other than a write error.
func (p *Prog) report(out *output.Writer, in input.Input, err error) {
	var odd *oddError
	var read *readError
	switch {
	case errors.As(err, &odd):
		out.Errorf("%s: input contains an odd number of tokens", label(in))
	case errors.As(err, &read):
		out.Errorf("%s: read error: %v", label(in), patherr.Unwrap(read.err))
	default:
		out.Errorf("%s: %v", label(in), patherr.Unwrap(err))
	}
}

// label names the input in the colon diagnostics. Like the digest checker
// does, the standard input is spelled out and never quoted; the quoting
// follows GNU's quotef.
func label(in input.Input) string {
	if in.Stdin {
		return "standard input"
	}
	return quote(in.Name)
}

// quote leaves alone the names safe as an unquoted shell word and wraps the
// others in single quotes, as GNU's shell-escape style does.
func quote(name string) string {
	if name != "" && utf8.ValidString(name) && quotable(name) {
		return name
	}
	return "'" + strings.ReplaceAll(name, "'", `'\''`) + "'"
}

// quotable follows the character classes of gnulib's shell-escape quoting:
// alphanumerics, a fixed set of punctuation and printable multibyte runes
// are safe, a few more are safe except up front or alone, and the rest,
// including every control byte, are not.
func quotable(name string) bool {
	for i, r := range name {
		switch {
		case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z', '0' <= r && r <= '9':
		case strings.ContainsRune("%+,-./:_]", r):
		case r >= utf8.RuneSelf && unicode.IsPrint(r):
		case r == '{' || r == '}':
			if len(name) == 1 {
				return false
			}
		case r == '#' || r == '~':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// tokenize splits the input into the items of its pairs on space, tab and
// newline only, as GNU does: every other byte, even a carriage return or a
// hash, belongs to an item.
func tokenize(data []byte) []string {
	fields := bytes.FieldsFunc(data, isSpace)
	tokens := make([]string, len(fields))
	for i, field := range fields {
		tokens[i] = string(field)
	}
	return tokens
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n'
}

// graph holds the pairs read: indeg counts the predecessors still to be
// emitted, and succs lists them, one entry per pair, duplicates included.
type graph struct {
	names []string
	index map[string]int
	indeg []int
	succs [][]int
}

func (g *graph) addPair(parent, child string) {
	j, k := g.node(parent), g.node(child)
	// An identical pair only marks the item as present.
	if j == k {
		return
	}
	g.indeg[k]++
	g.succs[j] = append(g.succs[j], k)
}

func (g *graph) node(name string) int {
	if i, ok := g.index[name]; ok {
		return i
	}
	i := len(g.names)
	g.index[name] = i
	g.names = append(g.names, name)
	g.indeg = append(g.indeg, 0)
	g.succs = append(g.succs, nil)
	return i
}

// sort writes a topological order of the graph to out, and returns each
// cycle it had to break, as GNU does: the items with no pending
// predecessors are queued in name order and drained first in, the
// successors of an item join the queue in the reverse order they were
// recorded, and when nothing is left to emit, one cycle is reported and
// its closing relation removed so the sort can resume. It returns the
// context error when ctx is done part way through the output.
func (g *graph) sort(ctx context.Context, out *output.Writer) ([][]string, error) {
	order := g.byName()
	emitted := make([]bool, len(g.names))
	var loops [][]string
	for done := 0; done < len(g.names); {
		queue := make([]int, 0, len(g.names))
		for _, i := range order {
			if g.indeg[i] == 0 && !emitted[i] {
				queue = append(queue, i)
			}
		}
		for len(queue) > 0 {
			i := queue[0]
			queue = queue[1:]
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if _, err := out.WriteString(g.names[i]); err != nil {
				return nil, err
			}
			if _, err := out.WriteString("\n"); err != nil {
				return nil, err
			}
			emitted[i] = true
			done++
			for _, k := range slices.Backward(g.succs[i]) {

				g.indeg[k]--
				if g.indeg[k] == 0 {
					queue = append(queue, k)
				}
			}
		}
		if done < len(g.names) {
			loops = append(loops, g.breakLoop(order, emitted))
		}
	}
	return loops, nil
}

func (g *graph) byName() []int {
	order := make([]int, len(g.names))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return strings.Compare(g.names[a], g.names[b])
	})
	return order
}

// breakLoop returns one cycle among the items not emitted yet, searched
// from the first of them in name order that reaches one, and removes the
// relation closing it. A cycle always remains while items are blocked, as
// each of them keeps an unemitted predecessor.
func (g *graph) breakLoop(order []int, emitted []bool) []string {
	const (
		fresh byte = iota
		onPath
		done
	)
	state := make([]byte, len(g.names))
	for i := range state {
		if emitted[i] {
			state[i] = done
		}
	}
	var path, cycle []int
	var walk func(int) bool
	walk = func(i int) bool {
		state[i] = onPath
		path = append(path, i)
		for _, k := range g.succs[i] {
			switch state[k] {
			case onPath:
				for n, j := range path {
					if j == k {
						cycle = append(cycle, path[n:]...)
						return true
					}
				}
			case fresh:
				if walk(k) {
					return true
				}
			}
		}
		state[i] = done
		path = path[:len(path)-1]
		return false
	}
	for _, i := range order {
		if state[i] == fresh && walk(i) {
			break
		}
	}

	g.removeEdge(cycle[len(cycle)-1], cycle[0])
	names := make([]string, len(cycle))
	for i, j := range cycle {
		names[i] = g.names[j]
	}
	return names
}

func (g *graph) removeEdge(parent, child int) {
	for s, k := range g.succs[parent] {
		if k == child {
			g.succs[parent] = slices.Delete(g.succs[parent], s, s+1)
			g.indeg[child]--
			return
		}
	}
}

type oddError struct{}

func (e *oddError) Error() string { return "input contains an odd number of tokens" }

type readError struct {
	err error
}

func (e *readError) Error() string { return "read error: " + e.err.Error() }

func (e *readError) Unwrap() error { return e.err }

// options holds the parsed command line options.
type options struct {
	count bool
}

// optSet describes the options of tsort.
var optSet getopt.Set

// usage describes the options of tsort.
const usage = `Usage: tsort [OPTION]... [FILE]
Write totally ordered list consistent with the partial ordering in FILE.
With no FILE, or when FILE is -, read standard input.

  -w
         set the exit status to the number of cycles found, capped at 124
` + stdopts.Tail

func parseFlags(args []string) (options, []string, error) {
	var opts options
	operands, err := optSet.Parse(args, func(opt rune, _ string) error {
		if opt != 'w' {
			return getopt.InvalidOption(opt)
		}
		opts.count = true
		return nil
	})
	if err != nil {
		return options{}, nil, err
	}
	return opts, operands, nil
}

var _ coreutils.Program = (*Prog)(nil)
