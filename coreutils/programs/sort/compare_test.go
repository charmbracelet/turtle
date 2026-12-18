package sort

import (
	"bytes"
	"cmp"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// refTransform is the original transformation of -d, -f and -i, building
// the transformed key.
func refTransform(ord ordering, key []byte) []byte {
	if !ord.transforms() {
		return key
	}
	out := make([]byte, 0, len(key))
	for i := 0; i < len(key); {
		r, size := utf8.DecodeRune(key[i:])
		i += size
		if r == utf8.RuneError && size == 1 {
			if ord.dictionary || ord.ignoreNonPrint {
				continue
			}
			out = append(out, key[i-1])
			continue
		}
		if ord.dictionary {
			if r != ' ' && r != '\t' {
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					continue
				}
				if ord.ignoreNonPrint && !unicode.IsPrint(r) {
					continue
				}
			}
		} else if ord.ignoreNonPrint && !unicode.IsPrint(r) {
			continue
		}
		if ord.foldCase {
			r = unicode.ToUpper(r)
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}

// refNumber is the original string based parsed number.
type refNumber struct {
	negative    bool
	whole, frac string
}

func refParseNumber(b []byte) refNumber {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
		i++
	}
	var n refNumber
	if i < len(b) && b[i] == '-' {
		n.negative = true
		i++
	}
	start := i
	for i < len(b) && isDigit(b[i]) {
		i++
	}
	n.whole = strings.TrimLeft(string(b[start:i]), "0")
	if i < len(b) && b[i] == '.' {
		i++
		start = i
		for i < len(b) && isDigit(b[i]) {
			i++
		}
		n.frac = strings.TrimRight(string(b[start:i]), "0")
	}
	return n
}

func refCompareNumeric(a, b []byte) int {
	na, nb := refParseNumber(a), refParseNumber(b)
	sign := func(n refNumber) int {
		switch {
		case n.whole == "" && n.frac == "":
			return 0
		case n.negative:
			return -1
		}
		return 1
	}
	sa, sb := sign(na), sign(nb)
	if sa != sb {
		return cmp.Compare(sa, sb)
	}
	if sa == 0 {
		return 0
	}
	c := cmp.Compare(len(na.whole), len(nb.whole))
	if c == 0 {
		c = strings.Compare(na.whole, nb.whole)
	}
	if c == 0 {
		c = strings.Compare(na.frac, nb.frac)
	}
	if sa < 0 {
		return -c
	}
	return c
}

func refUnitOrder(b []byte) int {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
		i++
	}
	minus := false
	if i < len(b) && b[i] == '-' {
		minus = true
		i++
	}
	var maxDigit byte
	for i < len(b) && isDigit(b[i]) {
		maxDigit = max(maxDigit, b[i])
		i++
	}
	if i < len(b) && b[i] == '.' {
		i++
		for i < len(b) && isDigit(b[i]) {
			maxDigit = max(maxDigit, b[i])
			i++
		}
	}
	order := 0
	if maxDigit > '0' && i < len(b) {
		order = humanUnitOrder(b[i])
	}
	if minus {
		return -order
	}
	return order
}

func refMonth(b []byte) int {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t') {
		i++
	}
	if len(b)-i < 3 {
		return 0
	}
	prefix := strings.ToUpper(string(b[i : i+3]))
	for m, name := range monthNames {
		if prefix == name {
			return m + 1
		}
	}
	return 0
}

// refCompare is the original comparison of two keys under ord.
func refCompare(ord ordering, a, b []byte) int {
	var c int
	switch ord.kind {
	case numeric:
		c = refCompareNumeric(a, b)
	case humanNumeric:
		c = cmp.Compare(refUnitOrder(a), refUnitOrder(b))
		if c == 0 {
			c = refCompareNumeric(a, b)
		}
	case month:
		c = cmp.Compare(refMonth(a), refMonth(b))
	case random:
		c = compareRandom(refTransform(ord, a), refTransform(ord, b))
	case version:
		c = compareVersion(a, b)
	default:
		c = bytes.Compare(refTransform(ord, a), refTransform(ord, b))
	}
	if ord.reverse {
		return -c
	}
	return c
}

// randomKey returns a key built from pieces likely to hit the edge cases of
// every ordering.
func randomKey(r *rand.Rand) []byte {
	pieces := []string{
		"", " ", "\t", "-", "+", ".", "0", "00", "1", "9", "007", "10", "0.0",
		"5.50", "123456789012345678901234567890", "k", "K", "M", "g", "T", "E",
		"Q", "x", "jan", "JAN", "Feb", "mAr", "dec", "DECEMBER", "ı", "ſ", "é",
		"É", "ß", "日本", "\x00", "\x7f", "\x80", "\xc3", "\xc3\xa9", "\xff",
		"\u00a0", "\u212a", "~", "a", "Z", "_", "!", "ǅ", "ﬀ", "\ufffd",
	}
	var key []byte
	for range r.IntN(6) {
		key = append(key, pieces[r.IntN(len(pieces))]...)
	}
	return key
}

func TestCompareMatchesReference(t *testing.T) {
	var orderings []ordering
	for kind := lexical; kind <= version; kind++ {
		for flags := range 16 {
			orderings = append(orderings, ordering{
				dictionary:     flags&1 != 0,
				foldCase:       flags&2 != 0,
				ignoreNonPrint: flags&4 != 0,
				reverse:        flags&8 != 0,
				kind:           kind,
			})
		}
	}

	r := rand.New(rand.NewPCG(1, 2))
	keys := make([][]byte, 400)
	for i := range keys {
		keys[i] = randomKey(r)
	}
	for _, ord := range orderings {
		t.Run(ordName(ord), func(t *testing.T) {
			for range 20000 {
				a, b := keys[r.IntN(len(keys))], keys[r.IntN(len(keys))]
				if r.IntN(4) == 0 {
					b = mutate(r, a)
				}
				want, got := cmp.Compare(refCompare(ord, a, b), 0), cmp.Compare(ord.compare(a, b), 0)
				if got != want {
					t.Fatalf("compare(%q, %q) = %d, want %d", a, b, got, want)
				}
			}
		})
	}
}

// mutate returns a copy of key with one byte changed, so nearly equal keys
// get compared too.
func mutate(r *rand.Rand, key []byte) []byte {
	out := bytes.Clone(key)
	if len(out) == 0 {
		return append(out, byte(r.IntN(256)))
	}
	out[r.IntN(len(out))] = byte(r.IntN(256))
	return out
}

func ordName(ord ordering) string {
	name := []string{"lexical", "numeric", "human", "month", "random", "version"}[ord.kind]
	for _, f := range []struct {
		set  bool
		name string
	}{{ord.dictionary, "d"}, {ord.foldCase, "f"}, {ord.ignoreNonPrint, "i"}, {ord.reverse, "r"}} {
		if f.set {
			name += "-" + f.name
		}
	}
	return name
}

// TestDictionaryIgnoreNonPrintMatchesGNU pins the GNU order of a few keys
// under -d -i in the C locale, where dictionary order keeps blanks even
// though -i treats a tab as nonprinting.
func TestDictionaryIgnoreNonPrintMatchesGNU(t *testing.T) {
	di := ordering{dictionary: true, ignoreNonPrint: true}
	tests := []struct {
		name string
		ord  ordering
		a, b string
		want int
	}{
		{"tab before space", di, "x\ty", "x y", -1},
		{"tab before letter", di, "x\ty", "xy", -1},
		{"space before letter", di, "a b", "ab", -1},
		{"control dropped", di, "a\x01c", "ac", 0},
		{"control ignored against letter", di, "a\x01b", "ab", 0},
		{"tab ignored without d", ordering{ignoreNonPrint: true}, "x\ty", "xy", 0},
		{"tab kept with fold", ordering{dictionary: true, ignoreNonPrint: true, foldCase: true}, "x\ty", "X\tY", 0},
		{"folded tab before space", ordering{dictionary: true, ignoreNonPrint: true, foldCase: true}, "x\ty", "X Y", -1},
		{"space after tab", di, "x\t y", "x \ty", -1},
		{"vertical tab dropped", di, "a\vb", "ab", 0},
		{"delete dropped", di, "a\x7fb", "ab", 0},
		{"newline dropped in a record", di, "a\nb", "ab", 0},
		{"fold does not lower", ordering{dictionary: true, ignoreNonPrint: true, foldCase: true}, "a", "A", 0},
		{"reverse tab order", ordering{dictionary: true, ignoreNonPrint: true, reverse: true}, "x\ty", "x y", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cmp.Compare(tt.ord.compare([]byte(tt.a), []byte(tt.b)), 0)
			if got != tt.want {
				t.Fatalf("compare(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestReadText(t *testing.T) {
	long := strings.Repeat("x", 3*minChunk+5)
	tests := []struct {
		name  string
		input string
		delim byte
		want  []string
	}{
		{"empty", "", '\n', nil},
		{"one empty line", "\n", '\n', []string{""}},
		{"no final newline", "a\nb", '\n', []string{"a", "b"}},
		{"empty lines", "\n\na\n\n", '\n', []string{"", "", "a", ""}},
		{"zero terminated", "a\nb\x00c\x00", 0, []string{"a\nb", "c"}},
		{"long lines across chunks", long + "\n" + long + "\nz", '\n', []string{long, long, "z"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, size := range []int{1, 7, 1 << 20} {
				var got []string
				r := &chunkReader{data: []byte(tt.input), size: size}
				txt, err := readText(r, tt.delim)
				if err != nil {
					t.Fatalf("readText() error = %v", err)
				}
				txt.each(tt.delim, func(line []byte) {
					got = append(got, string(line))
				})
				if !slices.Equal(got, tt.want) {
					t.Errorf("readText() with reads of %d = %q, want %q", size, got, tt.want)
				}
				if txt.lines != len(tt.want) {
					t.Errorf("readText() with reads of %d counted %d lines, want %d", size, txt.lines, len(tt.want))
				}
			}
		})
	}
}

// chunkReader returns its data in reads of at most size bytes.
type chunkReader struct {
	data []byte
	size int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), r.size)], r.data)
	r.data = r.data[n:]
	return n, nil
}
