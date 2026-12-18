package sort

import (
	"cmp"
	"unicode"
	"unicode/utf8"
)

// skipByte marks the ASCII bytes a fold table drops.
const skipByte = 0xFF

// foldTable describes the transformation -d, -f and -i make to keys, which
// are decoded as UTF-8: an ASCII byte maps through ascii, and each byte that
// doesn't start a valid encoding is kept as is, unless -d or -i apply.
type foldTable struct {
	dictionary     bool
	foldCase       bool
	ignoreNonPrint bool
	ascii          [utf8.RuneSelf]byte
}

// foldTables holds a table for each combination of -d, -f and -i.
var foldTables = func() (tables [8]foldTable) {
	for i := range tables {
		t := &tables[i]
		t.dictionary, t.foldCase, t.ignoreNonPrint = i&1 != 0, i&2 != 0, i&4 != 0
		for c := range rune(utf8.RuneSelf) {
			t.ascii[c] = byte(c)
			if !t.keeps(c) {
				t.ascii[c] = skipByte
			} else if t.foldCase {
				t.ascii[c] = byte(unicode.ToUpper(c))
			}
		}
	}
	return tables
}()

// table returns the fold table of the transformation of the ordering.
func (ord ordering) table() *foldTable {
	i := 0
	if ord.dictionary {
		i |= 1
	}
	if ord.foldCase {
		i |= 2
	}
	if ord.ignoreNonPrint {
		i |= 4
	}
	return &foldTables[i]
}

// keeps reports whether the rune r is significant. Dictionary order keeps
// blanks, including a tab, even when -i treats them as nonprinting.
func (t *foldTable) keeps(r rune) bool {
	if t.dictionary {
		if r == ' ' || r == '\t' {
			return true
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return !t.ignoreNonPrint || unicode.IsPrint(r)
}

// foldIter yields the bytes of a transformed key.
type foldIter struct {
	key    []byte
	i      int
	table  *foldTable
	buf    [utf8.UTFMax]byte
	bi, bn int
}

// next returns the next byte of the transformed key, and false at its end.
func (it *foldIter) next() (byte, bool) {
	if it.bi < it.bn {
		c := it.buf[it.bi]
		it.bi++
		return c, true
	}
	t := it.table
	for it.i < len(it.key) {
		c := it.key[it.i]
		if c < utf8.RuneSelf {
			it.i++
			if m := t.ascii[c]; m != skipByte {
				return m, true
			}
			continue
		}
		r, size := utf8.DecodeRune(it.key[it.i:])
		it.i += size
		if r == utf8.RuneError && size == 1 {
			// An invalid byte: not printable nor alphanumeric.
			if t.dictionary || t.ignoreNonPrint {
				continue
			}
			return c, true
		}
		if !t.keeps(r) {
			continue
		}
		if t.foldCase {
			r = unicode.ToUpper(r)
		}
		it.bn = utf8.EncodeRune(it.buf[:], r)
		it.bi = 1
		return it.buf[0], true
	}
	return 0, false
}

// compareFolded compares the keys a and b transformed as table demands,
// byte by byte, without building the transformed keys.
func compareFolded(a, b []byte, table *foldTable) int {
	ia := foldIter{key: a, table: table}
	ib := foldIter{key: b, table: table}
	for {
		// Fast path: plain ASCII bytes on both sides.
		if ia.bi == ia.bn && ib.bi == ib.bn && ia.i < len(a) && ib.i < len(b) {
			x, y := a[ia.i], b[ib.i]
			if x < utf8.RuneSelf && y < utf8.RuneSelf {
				mx, my := table.ascii[x], table.ascii[y]
				switch {
				case mx == skipByte:
					ia.i++
				case my == skipByte:
					ib.i++
				case mx != my:
					return cmp.Compare(mx, my)
				default:
					ia.i++
					ib.i++
				}
				continue
			}
		}
		ca, oka := ia.next()
		cb, okb := ib.next()
		switch {
		case !oka && !okb:
			return 0
		case !oka:
			return -1
		case !okb:
			return 1
		case ca != cb:
			return cmp.Compare(ca, cb)
		}
	}
}
