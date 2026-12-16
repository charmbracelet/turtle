package fmt

import (
	"math"
	"slices"
)

// capFlush writes the start of a paragraph which filled the buffers, as
// flush_paragraph in fmt.c does: the first n words are filled, and the
// lines up to the cheapest break near their end are written. The input
// column col is where fmt.c had read up to.
func (f *filler) capFlush(n, col int) error {
	first, other := runeLen(f.head), f.capIndent(col)
	words := f.words[:n]
	best, err := f.optimize(words, first, other, f.seam)
	if err != nil {
		return err
	}
	split, cheapest := n, cost(math.MaxInt64)
	for w := best[0].next; w != n; w = best[w].next {
		if c := best[w].cost - best[best[w].next].cost; c < cheapest {
			split, cheapest = w, c
		}
		if cheapest <= math.MaxInt64-lineCredit {
			cheapest += lineCredit
		}
	}
	if f.seam, err = f.putLines(words, best, split, first, other); err != nil {
		return err
	}
	rest := copy(f.words, f.words[split:])
	clear(f.words[rest:])
	f.words = f.words[:rest]
	f.wordBytes = 0
	for _, w := range f.words {
		f.wordBytes += len(w.text)
	}
	return nil
}

// capIndent returns the indent of the lines after the first one a cap
// flush writes, settling it as set_other_indent in fmt.c does for a
// paragraph that goes on, with col as the input column.
func (f *filler) capIndent(col int) int {
	switch {
	case f.opts.splitOnly:
	case f.opts.crown:
		// Before the second line, fmt.c settles the indent again later.
		if f.state == 2 {
			f.other = col
			f.body = padHead(f.base, col)
		}
		return col
	case f.opts.tagged:
		f.settleOther(col)
		if f.state == 2 {
			f.body = padHead(f.base, f.other)
		}
		return f.other
	}
	return runeLen(f.body)
}

// settleOther settles the secondary indent of a tagged paragraph as
// set_other_indent in fmt.c does, with col as the input column: a column
// off the first line's head becomes the indent, and otherwise the previous
// indent stays unless it would not distinguish the two heads, when the
// default one is picked.
func (f *filler) settleOther(col int) {
	first := runeLen(f.head)
	switch {
	case col != first:
		f.other = col
	case f.other == first && first == 0:
		f.other = defIndent
	case f.other == first:
		f.other = 0
	}
}

// best is the cheapest break after a word, with the length and the cost of
// the line it opens.
type best struct {
	next   int
	length int
	cost   cost
}

// optimize settles the break after every word, from the last one backwards
// so each choice sees the settled cost of the words it leaves over. The
// first line is indented to first and the others to other, and when seam
// is the length of the line a cap flush wrote last, the first line also
// weighs how far it falls from it. The result is valid until the next call.
func (f *filler) optimize(words []word, first, other, seam int) ([]best, error) {
	n := len(words)
	f.best = slices.Grow(f.best[:0], n+1)[:n+1]
	done := f.best
	done[n] = best{next: n, length: f.opts.width}
	for i := n - 1; i >= 0; i-- {
		if err := f.ctx.Err(); err != nil {
			return nil, err
		}
		line := first
		if i > 0 {
			line = other
		}
		line += words[i].chars
		var chosen best
		for j := i + 1; ; j++ {
			c := f.lineCost(done, j, line) + done[j].cost
			if i == 0 && seam > 0 {
				c += raggedCost(line - seam)
			}
			if chosen.next == 0 || c < chosen.cost {
				chosen = best{next: j, length: line, cost: c}
			}
			if j == n {
				break
			}
			line += words[j-1].space + words[j].chars
			if line > f.opts.width {
				break
			}
		}
		chosen.cost += f.baseCost(words, i)
		done[i] = chosen
	}
	return done, nil
}

// cost weighs a break as fmt.c does: the equivalent departure from the
// goal length, times ten.
type cost int64

func equiv(n int) cost {
	return cost(n * n)
}

func shortCost(n int) cost {
	return equiv(10 * n)
}

func raggedCost(n int) cost {
	return shortCost(n) / 2
}

func (f *filler) lineCost(done []best, j, line int) cost {
	if j == len(done)-1 {
		return 0
	}
	c := shortCost(f.opts.goal - line)
	if done[j].next != len(done)-1 {
		c += raggedCost(line - done[j].length)
	}
	return c
}

// baseCost is the constant component of breaking before a word: a bonus at
// the end of a sentence, and the penalties for a break that orphans a
// sentence's first or last word, all as the manual's sentence rules ask.
func (f *filler) baseCost(words []word, i int) cost {
	c := lineBase
	if i > 0 {
		prev := &words[i-1]
		switch {
		case prev.period:
			if prev.final {
				c -= sentenceBonus
			} else {
				c += noBreakCost
			}
		case prev.punct:
			c -= punctBonus
		case i > 1 && words[i-2].final:
			c += widowCost(prev.chars)
		}
	}
	if words[i].paren {
		c -= parenBonus
	} else if words[i].final {
		c += orphanCost(words[i].chars)
	}
	return c
}

func widowCost(n int) cost {
	return cost(widowBase / (n + 2))
}

func orphanCost(n int) cost {
	return cost(orphanBase / (n + 2))
}

// The cost table of fmt.c, in its units of a tenth of a column deviation.
const (
	lineBase      = cost(4900)   // EQUIV (70)
	widowBase     = 40000        // EQUIV (200), scaled by the word length
	orphanBase    = 22500        // EQUIV (150), scaled by the word length
	sentenceBonus = cost(2500)   // EQUIV (50)
	noBreakCost   = cost(360000) // EQUIV (600)
	parenBonus    = cost(1600)   // EQUIV (40)
	punctBonus    = cost(1600)   // EQUIV (40)
	lineCredit    = cost(9)      // EQUIV (3)
)
