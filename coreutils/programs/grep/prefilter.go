package grep

import (
	"bytes"
	"encoding/binary"
	"regexp/syntax"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// prefilter finds the lines which may match the patterns: the ones holding
// every needle. Each match holds them all, so the other lines are skipped
// without running the patterns.
type prefilter struct {
	needles []needle
	fold    bool // whether a needle is searched in the lowered input
}

// needle is a string every match holds. A folded one is searched in the
// input with its ASCII letters lowered: its own letters are lowered and
// fold to no rune other than their ASCII cases.
type needle struct {
	text []byte
	fold bool
}

// newPrefilter returns the prefilter of a pattern, or nil when a match may
// hold no needle. No needle holds the line terminator, since no line does.
func newPrefilter(pattern string, term byte) *prefilter {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return nil
	}
	var needles []needle
	for _, frag := range literalsOf(re.Simplify()).all() {
		needles = append(needles, frag.needles(term)...)
	}
	needles = keepNeedles(needles)
	if len(needles) == 0 {
		return nil
	}
	pre := &prefilter{needles: needles}
	for _, n := range needles {
		pre.fold = pre.fold || n.fold
	}
	return pre
}

// find returns the start of the first line of buf[from:end] holding every
// needle. buf holds complete lines from from to end, and low holds them
// with their ASCII letters lowered when a needle is folded. next holds
// where each needle occurs first at or after from, or anything below from
// when that isn't known yet.
func (pre *prefilter) find(buf, low []byte, from, end int, term byte, next []int) (int, bool) {
	start := from
	for {
		far := start
		for i, n := range pre.needles {
			if next[i] < start {
				hay := buf
				if n.fold {
					hay = low
				}
				at := bytes.Index(hay[start:end], n.text)
				if at < 0 {
					return 0, false
				}
				next[i] = start + at
			}
			far = max(far, next[i])
		}
		// No line before the one of the furthest needle holds them all.
		lineStart := start + bytes.LastIndexByte(buf[start:far], term) + 1
		if lineStart == start {
			return start, true
		}
		start = lineStart
	}
}

// lower writes src into dst with its ASCII letters lowered, eight bytes at
// a time.
func lower(dst, src []byte) {
	dst = dst[:len(src)]
	for len(src) >= 8 {
		binary.LittleEndian.PutUint64(dst, lowerWord(binary.LittleEndian.Uint64(src)))
		src, dst = src[8:], dst[8:]
	}
	for i, c := range src {
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		dst[i] = c
	}
}

// lowerWord lowers the ASCII capitals among the eight bytes of w. A byte's
// high bit is set in fromA when its low seven bits reach 'A', and in pastZ
// when they pass 'Z', with no carry into the next byte. The capitals have
// it set in fromA only, and clear in w.
func lowerWord(w uint64) uint64 {
	const ones, highs = 0x0101010101010101, 0x8080808080808080
	low7 := w &^ highs
	fromA := low7 + (0x80-'A')*ones
	pastZ := low7 + (0x80-'Z'-1)*ones
	capitals := fromA &^ pastZ &^ w & highs
	return w | capitals>>2
}

// fragment is a string of a pattern, matched exactly or folding case.
type fragment struct {
	runes []rune
	fold  bool
}

// literals tells which fragments the matches of a pattern hold.
type literals struct {
	exact    bool       // whether text is the only match
	text     fragment   // the only match, when exact
	required []fragment // the fragments every match holds, when not exact
}

// all returns every fragment each match holds.
func (l literals) all() []fragment {
	if l.exact && len(l.text.runes) > 0 {
		return []fragment{l.text}
	}
	return l.required
}

// literalsOf returns the literals of a simplified pattern. It is only sure
// of the fragments it returns, never of their absence.
func literalsOf(re *syntax.Regexp) literals {
	switch re.Op {
	case syntax.OpLiteral:
		return literals{exact: true, text: fragment{runes: re.Rune, fold: re.Flags&syntax.FoldCase != 0}}
	case syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText,
		syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return literals{exact: true}
	case syntax.OpCapture:
		return literalsOf(re.Sub[0])
	case syntax.OpPlus:
		return literals{required: literalsOf(re.Sub[0]).all()}
	case syntax.OpConcat:
		return concatLiterals(re.Sub)
	case syntax.OpAlternate:
		return alternateLiterals(re.Sub)
	}
	return literals{}
}

// concatLiterals returns the literals of a concatenation, whose adjacent
// exact parts join into one fragment.
func concatLiterals(subs []*syntax.Regexp) literals {
	out := literals{exact: true}
	var run fragment
	flush := func() {
		if len(run.runes) > 0 {
			out.required = append(out.required, run)
		}
		run = fragment{}
	}
	for _, sub := range subs {
		lits := literalsOf(sub)
		if !lits.exact {
			out.exact = false
			flush()
			out.required = append(out.required, lits.required...)
			continue
		}
		if len(lits.text.runes) == 0 {
			continue
		}
		if len(run.runes) > 0 && run.fold != lits.text.fold {
			out.exact = false
			flush()
		}
		// run.runes is owned, never a slice of the pattern's literals.
		run = fragment{runes: append(run.runes, lits.text.runes...), fold: lits.text.fold}
	}
	if out.exact {
		out.text = run
		return out
	}
	flush()
	return out
}

// alternateLiterals returns the literals of an alternation: the fragments
// of its first branch which every other branch holds too.
func alternateLiterals(subs []*syntax.Regexp) literals {
	branches := make([][]fragment, len(subs))
	for i, sub := range subs {
		branches[i] = literalsOf(sub).all()
	}
	var out literals
	for _, frag := range branches[0] {
		shared := true
		for _, branch := range branches[1:] {
			shared = shared && slices.ContainsFunc(branch, frag.within)
		}
		if shared {
			out.required = append(out.required, frag)
		}
	}
	return out
}

// within reports whether every string matching other holds a string
// matching f.
func (f fragment) within(other fragment) bool {
	return f.fold == other.fold && strings.Contains(string(other.runes), string(f.runes))
}

// needles returns the needles of a fragment: its runs of runes that stand
// for one string of the input.
func (f fragment) needles(term byte) []needle {
	var out []needle
	var text []byte
	flush := func() {
		if len(text) > 0 {
			// Without letters, a folded needle matches only itself.
			fold := f.fold && bytes.ContainsFunc(text, isASCIILetter)
			out = append(out, needle{text: text, fold: fold})
		}
		text = nil
	}
	for _, r := range f.runes {
		if !searchable(r, f.fold, term) {
			flush()
			continue
		}
		if f.fold && 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		text = utf8.AppendRune(text, r)
	}
	flush()
	return out
}

func isASCIILetter(r rune) bool {
	return 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z'
}

// searchable reports whether a rune of a fragment stands for one string of
// the input, once lowered. The replacement character doesn't, since the
// invalid bytes match it too, and neither does a non-ASCII rune with cases,
// nor one folding to a non-ASCII one, like k to the Kelvin sign. A line
// never holds its terminator.
func searchable(r rune, fold bool, term byte) bool {
	if r == utf8.RuneError || r == rune(term) {
		return false
	}
	if !fold {
		return true
	}
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f >= utf8.RuneSelf || r >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// maxNeedles bounds the needles a line is searched for: a few long ones
// already skip most lines, and each one costs a search at every step of
// find.
const maxNeedles = 4

// keepNeedles returns the longest needles, up to maxNeedles, leaving out
// the ones another kept needle holds. The folded needles are only kept
// without exact ones, since they need the whole input lowered.
func keepNeedles(needles []needle) []needle {
	if slices.ContainsFunc(needles, func(n needle) bool { return !n.fold }) {
		needles = slices.DeleteFunc(needles, func(n needle) bool { return n.fold })
	}
	slices.SortStableFunc(needles, func(a, b needle) int {
		return len(b.text) - len(a.text)
	})
	var kept []needle
	for _, n := range needles {
		if len(kept) == maxNeedles {
			break
		}
		held := slices.ContainsFunc(kept, func(k needle) bool {
			return k.fold == n.fold && bytes.Contains(k.text, n.text)
		})
		if !held {
			kept = append(kept, n)
		}
	}
	return kept
}
