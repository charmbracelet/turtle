package fmt

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/testutil"
	"charm.land/turtle/fsx"
)

// testFS holds the fixtures used by the tests:
//
//	para.txt:  "hello\nworld\n\nfoo\n"
//	tabbed.txt: "a\tb\n"
//	nonl.txt:  "abc" (no trailing newline)
//	short.txt: "ab\n"
//	one.txt:   "hello\n" and two.txt "world\n", for file boundaries
//	"-g":      "x\n" (a file named like an option)
func testFS() fsx.MemoryFS {
	return fsx.MemoryFS{
		"para.txt":   {Data: []byte("hello\nworld\n\nfoo\n")},
		"tabbed.txt": {Data: []byte("a\tb\n")},
		"nonl.txt":   {Data: []byte("abc")},
		"short.txt":  {Data: []byte("ab\n")},
		"one.txt":    {Data: []byte("hello\n")},
		"two.txt":    {Data: []byte("world\n")},
		"-g":         {Data: []byte("x\n")},
	}
}

// digitHint is the two-line fmt.c notice for a -WIDTH-looking argument in
// any position but the first, closed with the standard try-help hint.
const digitHint = "fmt: invalid option -- 7; -WIDTH is recognized only " +
	"when it is the first\noption; use -w N instead\n" +
	"Try 'fmt --help' for more information.\n"

func TestRunReflow(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "short lines of a paragraph are joined",
			Stdin: strings.NewReader("hello\nworld\n"),
			Want:  "hello world\n",
		},
		{
			Name:  "no operands read the standard input",
			Stdin: strings.NewReader("hello\n"),
			Want:  "hello\n",
		},
		{
			Name:  "an empty input produces no output",
			Stdin: strings.NewReader(""),
			Want:  "",
		},
		{
			Name:  "a blank line ends a paragraph",
			Stdin: strings.NewReader("aaa\n\nbbb\n"),
			Want:  "aaa\n\nbbb\n",
		},
		{
			Name:  "a whitespace-only line ends a paragraph and prints empty",
			Stdin: strings.NewReader("aaa\n  \nbbb\n"),
			Want:  "aaa\n\nbbb\n",
		},
		{
			Name:  "lines with different indentation are not joined",
			Stdin: strings.NewReader("  aaa\nbbb\n"),
			Want:  "  aaa\nbbb\n",
		},
		{
			Name:  "the indentation is kept on every filled line",
			Stdin: strings.NewReader("  aaa bbb ccc ddd\n  eee\n"),
			Args:  []string{"-w", "12"},
			Want:  "  aaa\n  bbb ccc\n  ddd eee\n",
		},
		{
			Name:  "the spacing between words is preserved",
			Stdin: strings.NewReader("hello   world\n"),
			Want:  "hello   world\n",
		},
		{
			Name:  "a sentence at the end of a line keeps two spaces when joined",
			Stdin: strings.NewReader("one.\ntwo\n"),
			Want:  "one.  two\n",
		},
		{
			Name:  "a trailing space before the newline still ends the sentence",
			Stdin: strings.NewReader("one. \ntwo\n"),
			Want:  "one.  two\n",
		},
		{
			Name:  "the spaces at the end of a joined line collapse to one",
			Stdin: strings.NewReader("x \ny\n"),
			Want:  "x y\n",
		},
		{
			Name:  "a missing final newline is added",
			Stdin: strings.NewReader("abc"),
			Want:  "abc\n",
		},
		{
			Name:  "tabs are introduced in the output spacing",
			Stdin: strings.NewReader("a\tb\n"),
			Want:  "a\tb\n",
		},
		{
			Name:  "a one column tab gap becomes a space",
			Stdin: strings.NewReader("abcdefg\th\n"),
			Want:  "abcdefg h\n",
		},
		{
			Name:  "the last line fills to the width past the goal",
			Stdin: strings.NewReader(strings.Repeat("aaaaaaaa ", 8) + "b\n"),
			Want:  strings.Repeat("aaaaaaaa ", 8) + "b\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunWidth(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "lines are packed up to the width",
			Stdin: strings.NewReader("aaaa bbbb cccc dddd\n"),
			Args:  []string{"-w", "10"},
			Want:  "aaaa bbbb\ncccc dddd\n",
		},
		{
			Name:  "a word longer than the width stands alone",
			Stdin: strings.NewReader("aa aaaaaaaa bb\n"),
			Args:  []string{"-w", "5"},
			Want:  "aa\naaaaaaaa\nbb\n",
		},
		{
			Name:  "an attached width",
			Stdin: strings.NewReader("ab cd ef\n"),
			Args:  []string{"-w3"},
			Want:  "ab\ncd\nef\n",
		},
		{
			Name:  "the last width wins",
			Stdin: strings.NewReader("ab cd ef\n"),
			Args:  []string{"-w", "5", "-w", "3"},
			Want:  "ab\ncd\nef\n",
		},
		{
			Name:  "the width counts characters, and the orphan rule moves the break",
			Stdin: strings.NewReader("á é ó\n"),
			Args:  []string{"-w", "3"},
			Want:  "á\né ó\n",
		},
		{
			Name:  "the width includes the indentation",
			Stdin: strings.NewReader("  aaa aaa aaa\n"),
			Args:  []string{"-w", "8"},
			Want:  "  aaa\n  aaa\n  aaa\n",
		},
		{
			Name:  "a zero width fills one word per line",
			Stdin: strings.NewReader("aa bb\n"),
			Args:  []string{"-w", "0"},
			Want:  "aa\nbb\n",
		},
		{
			Name:  "the largest accepted width fills normally",
			Stdin: strings.NewReader("aa bb\n"),
			Args:  []string{"-w", "2500"},
			Want:  "aa bb\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunGoal(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "a goal alone widens the limit to goal plus ten",
			Stdin: strings.NewReader("aa bb cc dd ee ff\n"),
			Args:  []string{"-g", "5"},
			Want:  "aa bb\ncc dd ee ff\n",
		},
		{
			Name:  "the goal breaks well before the width",
			Stdin: strings.NewReader("aaa bbb ccc ddd eee fff\n"),
			Args:  []string{"-g", "5", "-w", "20"},
			Want:  "aaa\nbbb ccc ddd eee fff\n",
		},
		{
			Name:  "the last goal wins",
			Stdin: strings.NewReader("aa bb cc dd\n"),
			Args:  []string{"-g", "2", "-g", "8", "-w", "20"},
			Want:  "aa bb cc dd\n",
		},
		{
			Name:  "a goal equal to the width is accepted",
			Stdin: strings.NewReader("aa bb cc\n"),
			Args:  []string{"-g", "10", "-w", "10"},
			Want:  "aa bb cc\n",
		},
		{
			Name:  "a goal equal to the default width is accepted",
			Stdin: strings.NewReader("aa bb\n"),
			Args:  []string{"-g", "75"},
			Want:  "aa bb\n",
		},
		{
			Name:  "a zero goal widens to ten and fills one line",
			Stdin: strings.NewReader("aa bb\n"),
			Args:  []string{"-g", "0"},
			Want:  "aa bb\n",
		},
		{
			Name:  "a goal over the default fits a larger explicit width",
			Stdin: strings.NewReader("aa bb\n"),
			Args:  []string{"-g", "80", "-w", "90"},
			Want:  "aa bb\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunGoalReject(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "a goal above the width is rejected",
			Stdin:    strings.NewReader("aaaa bbbb cccc dddd\n"),
			Args:     []string{"-g", "20", "-w", "10"},
			WantErr:  "fmt: invalid goal: 20\n",
			WantExit: 1,
		},
		{
			Name:     "a goal one over the width is rejected",
			Stdin:    strings.NewReader("aa bb\n"),
			Args:     []string{"-g", "11", "-w", "10"},
			WantErr:  "fmt: invalid goal: 11\n",
			WantExit: 1,
		},
		{
			Name:     "a goal one over the default width is rejected",
			Stdin:    strings.NewReader("aa bb\n"),
			Args:     []string{"-g", "76"},
			WantErr:  "fmt: invalid goal: 76\n",
			WantExit: 1,
		},
		{
			Name:     "a goal alone above the default width is rejected",
			Stdin:    strings.NewReader("aa bb\n"),
			Args:     []string{"-g", "80"},
			WantErr:  "fmt: invalid goal: 80\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunSplitOnly(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "short lines are not joined",
			Stdin: strings.NewReader("hello\nworld\n"),
			Args:  []string{"-s"},
			Want:  "hello\nworld\n",
		},
		{
			Name:  "long lines are still split",
			Stdin: strings.NewReader("aaaa bbbb cccc dddd\n"),
			Args:  []string{"-s", "-w", "10"},
			Want:  "aaaa bbbb\ncccc dddd\n",
		},
		{
			Name: "the goal applies to the split lines too",
			Stdin: strings.NewReader(
				"aaaaaaaaa aaaaaaaaa aaaaaaaaa aaaaaaaaa aaaaaaaaa\n"),
			Args: []string{"-s", "-w", "40", "-g", "28"},
			Want: "aaaaaaaaa aaaaaaaaa aaaaaaaaa\naaaaaaaaa aaaaaaaaa\n",
		},
		{
			Name:  "a word longer than the width stands alone",
			Stdin: strings.NewReader("aaaaaaaaaa bbbbbbbbbb\n"),
			Args:  []string{"-s", "-w", "5"},
			Want:  "aaaaaaaaaa\nbbbbbbbbbb\n",
		},
		{
			Name:  "grouped with uniform spacing breaks at the sentence",
			Stdin: strings.NewReader("aa.  bb cc\n"),
			Args:  []string{"-su", "-w", "8"},
			Want:  "aa.\nbb cc\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunUniform(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the spacing between words is reduced to one",
			Stdin: strings.NewReader("hello   world\n"),
			Args:  []string{"-u"},
			Want:  "hello world\n",
		},
		{
			Name:  "two spaces follow a sentence break",
			Stdin: strings.NewReader("one.  two\n"),
			Args:  []string{"-u"},
			Want:  "one.  two\n",
		},
		{
			Name:  "one space follows a word ending in punctuation with a single space",
			Stdin: strings.NewReader("one. two\n"),
			Args:  []string{"-u"},
			Want:  "one. two\n",
		},
		{
			Name:  "the end of a line counts as a sentence break",
			Stdin: strings.NewReader("one.\ntwo\n"),
			Args:  []string{"-u"},
			Want:  "one.  two\n",
		},
		{
			Name:  "closing quotes and parentheses don't hide the mark",
			Stdin: strings.NewReader("end.\"" + "   next\n"),
			Args:  []string{"-u"},
			Want:  "end.\"" + "  next\n",
		},
		{
			Name:  "a quote closing the parenthesis run hides no mark",
			Stdin: strings.NewReader("end)\"  next\n"),
			Args:  []string{"-u"},
			Want:  "end)\" next\n",
		},
		{
			Name:  "the closing parentheses hide the period",
			Stdin: strings.NewReader("end)  next\n"),
			Args:  []string{"-u"},
			Want:  "end) next\n",
		},
		{
			Name:  "the period before the closing hides it too",
			Stdin: strings.NewReader("end.)  next\n"),
			Args:  []string{"-u"},
			Want:  "end.)  next\n",
		},
		{
			Name:  "a single trailing space before the newline ends the sentence",
			Stdin: strings.NewReader("one. \ntwo\n"),
			Args:  []string{"-u"},
			Want:  "one.  two\n",
		},
		{
			Name:  "the sentence bonus prefers breaking after the mark",
			Stdin: strings.NewReader("aa.  bb cc dd\n"),
			Args:  []string{"-u", "-w", "8"},
			Want:  "aa.\nbb cc dd\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunPrefix(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "only prefixed lines are formatted and joined",
			Stdin: strings.NewReader(
				"# hello\n# world\nplain text\n# foo\n"),
			Args: []string{"-p", "# "},
			Want: "# hello world\nplain text\n# foo\n",
		},
		{
			Name:  "the prefix is re-attached to every filled line",
			Stdin: strings.NewReader("# aaa bbb ccc\n"),
			Args:  []string{"-p", "#", "-w", "10"},
			Want:  "# aaa\n# bbb ccc\n",
		},
		{
			Name:  "whitespace before the prefix is kept",
			Stdin: strings.NewReader("  # hello\n  # world\n"),
			Args:  []string{"-p", "#"},
			Want:  "  # hello world\n",
		},
		{
			Name:  "a different whitespace before the prefix starts a new paragraph",
			Stdin: strings.NewReader("  # one\n# two\n"),
			Args:  []string{"-p", "#"},
			Want:  "  # one\n# two\n",
		},
		{
			Name:  "blank lines pass through and split paragraphs",
			Stdin: strings.NewReader("# one\n\n# two\n"),
			Args:  []string{"-p", "#"},
			Want:  "# one\n\n# two\n",
		},
		{
			Name:  "a trimmed prefix tail demands the following whitespace",
			Stdin: strings.NewReader("# a\n#nospace\n# b\n"),
			Args:  []string{"-p", "# "},
			Want:  "# a\n#nospace\n# b\n",
		},
		{
			Name:  "a plain hash matches even without the space",
			Stdin: strings.NewReader("# a\n#b c\n"),
			Args:  []string{"-p", "#", "-w", "10"},
			Want:  "# a\n#b c\n",
		},
		{
			Name:  "a trimmed prefix head demands the leading blanks",
			Stdin: strings.NewReader(" # a\n# b\n # c\n"),
			Args:  []string{"-p", " # "},
			Want:  " # a\n# b\n # c\n",
		},
		{
			Name:  "two trimmed trailing spaces ask for two",
			Stdin: strings.NewReader("#  a\n# b\n"),
			Args:  []string{"-p", "#  "},
			Want:  "#  a\n# b\n",
		},
		{
			Name:  "tabbed blanks before the prefix come back as a tab",
			Stdin: strings.NewReader("\t# one\n\t# two\n"),
			Args:  []string{"-p", "#"},
			Want:  "\t# one two\n",
		},
		{
			Name:  "the column behind the prefix splits the paragraph",
			Stdin: strings.NewReader("# a\n#  b\n"),
			Args:  []string{"-p", "#"},
			Want:  "# a\n#  b\n",
		},
		{
			Name:  "a spaces-only prefix requires the indentation",
			Stdin: strings.NewReader("aa\nbb\n"),
			Args:  []string{"-p", "  "},
			Want:  "aa\nbb\n",
		},
		{
			Name:  "a spaces-only prefix joins the indented lines",
			Stdin: strings.NewReader("  aa\n  bb\n"),
			Args:  []string{"-p", "  "},
			Want:  "  aa bb\n",
		},
		{
			Name:  "a spaces-only prefix passes the shallow lines through",
			Stdin: strings.NewReader("  aa\nbb\n  cc\n"),
			Args:  []string{"-p", "  "},
			Want:  "  aa\nbb\n  cc\n",
		},
		{
			Name:  "a blank line keeps the prefix lead",
			Stdin: strings.NewReader("  aa\n   \n  bb\n"),
			Args:  []string{"-p", "  "},
			Want:  "  aa\n  \n  bb\n",
		},
		{
			Name:  "a prefix present then absent ends the paragraph",
			Stdin: strings.NewReader("# a\nx b\n# c\n"),
			Args:  []string{"-p", "#"},
			Want:  "# a\nx b\n# c\n",
		},
		{
			Name:  "a tabbed line with the prefix keeps the tab",
			Stdin: strings.NewReader("x\ty\n"),
			Args:  []string{"-p", "# "},
			Want:  "x\ty\n",
		},
		{
			Name:  "the prefix counts toward the width",
			Stdin: strings.NewReader("##### aaaaa bbbbb\n"),
			Args:  []string{"-p", "#####", "-w", "10"},
			Want:  "##### aaaaa\n##### bbbbb\n",
		},
		{
			Name:  "the spacing after the prefix is kept",
			Stdin: strings.NewReader("#  aaa bbb\n"),
			Args:  []string{"-p", "#"},
			Want:  "#  aaa bbb\n",
		},
		{
			Name:  "an empty prefix matches every line",
			Stdin: strings.NewReader("hello\nworld\n"),
			Args:  []string{"-p", ""},
			Want:  "hello world\n",
		},
		{
			Name:  "split-only splits only the prefixed lines",
			Stdin: strings.NewReader("# aaa bbb ccc\nplain line here\n"),
			Args:  []string{"-p", "#", "-s", "-w", "10"},
			Want:  "# aaa\n# bbb ccc\nplain line here\n",
		},
		{
			Name:  "uniform spacing applies to the prefixed lines",
			Stdin: strings.NewReader("# a  b\n# c\n"),
			Args:  []string{"-p", "#", "-u"},
			Want:  "# a b c\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunCrown(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the first line fills at its head, the body at the second's",
			Stdin: strings.NewReader("term\n  body one two three four five six\n"),
			Args:  []string{"-c", "-w", "15"},
			Want:  "term body one\n  two three\n  four five six\n",
		},
		{
			Name:  "a second line shallower than the first hangs at its own",
			Stdin: strings.NewReader("    term\n  body one\n  more words\n"),
			Args:  []string{"-c", "-w", "12"},
			Want:  "    term\n  body one\n  more words\n",
		},
		{
			Name:  "the second line joins even with a different indentation",
			Stdin: strings.NewReader("aaa bbb\n  ccc\n"),
			Args:  []string{"-c"},
			Want:  "aaa bbb ccc\n",
		},
		{
			Name: "lines after the second join only at the second's indentation",
			Stdin: strings.NewReader(
				"a\n  b c\n  d e\nf g\n"),
			Args: []string{"-c", "-w", "5"},
			Want: "a b c\n  d e\nf g\n",
		},
		{
			Name:  "crown spacing is uniform with -u",
			Stdin: strings.NewReader("term\n  a   b.\n"),
			Args:  []string{"-c", "-u"},
			Want:  "term a b.\n",
		},
		{
			Name:  "crown with split-only keeps every line",
			Stdin: strings.NewReader("aaa bbb\n  ccc\nddd\n"),
			Args:  []string{"-c", "-s"},
			Want:  "aaa bbb\n  ccc\nddd\n",
		},
		{
			Name: "crown with a prefix fills behind it",
			Stdin: strings.NewReader(
				"# term\n#  body one two three four five\n"),
			Args: []string{"-c", "-p", "#", "-w", "16"},
			Want: "# term body one\n#  two three\n#  four five\n",
		},
		{
			Name:  "crown wins over tagged",
			Stdin: strings.NewReader("aaa bbb\nccc ddd\n"),
			Args:  []string{"-c", "-t"},
			Want:  "aaa bbb ccc ddd\n",
		},
		{
			Name:  "long option",
			Stdin: strings.NewReader("a\n  b\n"),
			Args:  []string{"--crown-margin"},
			Want:  "a b\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunTagged(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "differently indented bodies join the tag like crown",
			Stdin: strings.NewReader("tag\n  body one two three four five six\n"),
			Args:  []string{"-t", "-w", "12"},
			Want:  "tag body\n  one two\n  three four\n  five six\n",
		},
		{
			Name:  "a first line indented like the second is a one-line paragraph",
			Stdin: strings.NewReader("aaa bbb\nccc ddd\n"),
			Args:  []string{"-t", "-w", "20"},
			Want:  "aaa bbb\nccc ddd\n",
		},
		{
			Name:  "a too long tag wraps at the three column default indent",
			Stdin: strings.NewReader("aaaa bbbb cccc\n"),
			Args:  []string{"-t", "-w", "7"},
			Want:  "aaaa\n   bbbb\n   cccc\n",
		},
		{
			Name: "a single line paragraph keeps the secondary of the last one",
			Stdin: strings.NewReader(
				"tag\n  a b\n\nxxxx yyyy zzzz wwww vvvv\n"),
			Args: []string{"-t", "-w", "20"},
			Want: "tag a b\n\nxxxx yyyy zzzz\n  wwww vvvv\n",
		},
		{
			Name:  "a second line shallower than the first joins the tag",
			Stdin: strings.NewReader("    aa bb\n  cc dd ee ff\n"),
			Args:  []string{"-t", "-w", "14"},
			Want:  "    aa bb cc\n  dd ee ff\n",
		},
		{
			Name: "a single line paragraph with no secondary of its own breaks to zero",
			Stdin: strings.NewReader(
				"t\n    x\n\naaaa bbbb cccc\n"),
			Args: []string{"-t", "-w", "10"},
			Want: "t x\n\naaaa bbbb\n    cccc\n",
		},
		{
			Name:  "multiple body lines join the tag",
			Stdin: strings.NewReader("tag\n  a b\n  c d\n"),
			Args:  []string{"-t", "-w", "30"},
			Want:  "tag a b c d\n",
		},
		{
			Name:  "tagged with split-only keeps every line",
			Stdin: strings.NewReader("aaa\n  bbb\n"),
			Args:  []string{"-t", "-s"},
			Want:  "aaa\n  bbb\n",
		},
		{
			Name:  "tagged spacing is uniform with -u",
			Stdin: strings.NewReader("tag\n  one.  two\n"),
			Args:  []string{"-t", "-u"},
			Want:  "tag one.  two\n",
		},
		{
			Name: "tagged with a prefix splits paragraphs on the whitespace",
			Stdin: strings.NewReader(
				"  # tag\n# body\n  # more\n"),
			Args: []string{"-t", "-p", "#", "-w", "30"},
			Want: "  # tag\n# body\n  # more\n",
		},
		{
			Name:  "long option",
			Stdin: strings.NewReader("aaa\nbbb\n"),
			Args:  []string{"--tagged-paragraph"},
			Want:  "aaa\nbbb\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunLegacyWidth(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "digits as the first argument set the width",
			Stdin: strings.NewReader(strings.Repeat("aaaaaaaa ", 8) + "bb\n"),
			Args:  []string{"-72"},
			Want: strings.Repeat("aaaaaaaa ", 6) + "aaaaaaaa\n" +
				"aaaaaaaa bb\n",
		},
		{
			Name:  "a single digit width",
			Stdin: strings.NewReader("aa bb\n"),
			Args:  []string{"-1"},
			Want:  "aa\nbb\n",
		},
		{
			Name:  "the legacy width mixes with the other options",
			Stdin: strings.NewReader("aa bb cc\n"),
			Args:  []string{"-10", "-u"},
			Want:  "aa bb cc\n",
		},
		{
			Name:  "a two digit width",
			Stdin: strings.NewReader("aa bb cc dd ee ff gg hh\n"),
			Args:  []string{"-10"},
			Want:  "aa bb cc\ndd ee ff\ngg hh\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunSentences(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "the manual's case keeps sentences whole across the breaks",
			Stdin: strings.NewReader("aa.  bb. cc dd ee ff gg hh ii\n"),
			Args:  []string{"-w", "12"},
			Want:  "aa.  bb. cc\ndd ee ff gg\nhh ii\n",
		},
		{
			Name:  "no break before the last word of the paragraph",
			Stdin: strings.NewReader("aa bb cc dd\n"),
			Args:  []string{"-w", "9"},
			Want:  "aa bb\ncc dd\n",
		},
		{
			Name:  "no break alone after the first word of a sentence",
			Stdin: strings.NewReader("one.  two three four five six.\n"),
			Args:  []string{"-w", "15"},
			Want:  "one.  two three\nfour five six.\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunCostRules(t *testing.T) {
	// Selections mirroring the differential corpus, each pinning one rule
	// of the cost model from fmt.c.
	tests := []testutil.Case{
		{
			Name:  "no penalty for breaking after punctuation",
			Stdin: strings.NewReader("aaa bbb, ccc dddd\n"),
			Args:  []string{"-w", "13"},
			Want:  "aaa bbb,\nccc dddd\n",
		},
		{
			Name:  "a period inside a sentence avoids a break there",
			Stdin: strings.NewReader("e.g. is fine here now\n"),
			Args:  []string{"-w", "14"},
			Want:  "e.g. is fine\nhere now\n",
		},
		{
			Name:  "an open parenthesis prefers the break before it",
			Stdin: strings.NewReader("aa (bb cc dd ee\n"),
			Args:  []string{"-w", "12"},
			Want:  "aa (bb cc\ndd ee\n",
		},
		{
			Name:  "adjacent lines are kept even, not just full",
			Stdin: strings.NewReader("aaaa bbbb cccc dddd eeee\n"),
			Args:  []string{"-w", "15"},
			Want:  "aaaa bbbb cccc\ndddd eeee\n",
		},
		{
			Name:  "a tabbed gap between words returns as a tab",
			Stdin: strings.NewReader("aa bb\tcc\n"),
			Want:  "aa bb\tcc\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunLongParagraph(t *testing.T) {
	// Like fmt.c, the start of a paragraph past its buffers of 1000 words
	// or 5000 bytes is written before the rest is read, at a costed seam,
	// as GNU fmt 9.12 writes these.
	line := func(n int) string {
		return strings.Repeat("word ", n-1) + "word\n"
	}
	long := strings.Repeat("x", 6000)
	tests := []testutil.Case{
		{
			Name:  "a paragraph past the word buffer",
			Stdin: strings.NewReader(strings.Repeat("word ", 1200) + "end\n"),
			Want: strings.Repeat(line(14), 67) + strings.Repeat(line(15), 3) +
				strings.Repeat(line(14), 15) + strings.Repeat("word ", 7) + "end\n",
		},
		{
			Name:  "a word past the byte buffer",
			Stdin: strings.NewReader("  " + long + " end\n"),
			Want:  long[:5000] + "  " + long[5000:] + "\n  end\n",
		},
		{
			Name:  "words past the byte buffer",
			Stdin: strings.NewReader("a " + long + "\n"),
			Want:  "a\n" + long[:5000] + long[5000:] + "\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunFiles(t *testing.T) {
	tests := []testutil.Case{
		{
			Name: "a file operand",
			FS:   testFS(),
			Args: []string{"para.txt"},
			Want: "hello world\n\nfoo\n",
		},
		{
			Name: "files are filled separately",
			FS:   testFS(),
			Args: []string{"para.txt", "short.txt"},
			Want: "hello world\n\nfoo\nab\n",
		},
		{
			Name:  "dash reads the standard input",
			Stdin: strings.NewReader("aa bb cc\n"),
			FS:    testFS(),
			Args:  []string{"-w", "3", "-"},
			Want:  "aa\nbb\ncc\n",
		},
		{
			Name: "paragraphs do not continue across files",
			FS:   testFS(),
			Args: []string{"one.txt", "two.txt"},
			Want: "hello\nworld\n",
		},
		{
			Name: "tabs are introduced from a file",
			FS:   testFS(),
			Args: []string{"tabbed.txt"},
			Want: "a\tb\n",
		},
		{
			Name: "a file without a trailing newline ends with one",
			FS:   testFS(),
			Args: []string{"nonl.txt"},
			Want: "abc\n",
		},
		{
			Name: "a file named like an option after a double dash",
			FS:   testFS(),
			Args: []string{"--", "-g"},
			Want: "x\n",
		},
		{
			Name:     "a missing file doesn't stop the other files",
			FS:       testFS(),
			Args:     []string{"missing.txt", "short.txt"},
			Want:     "ab\n",
			WantErr:  "fmt: missing.txt: file does not exist\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunOptions(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "invalid option",
			Args:     []string{"-x"},
			WantErr:  "fmt: invalid option -- 'x'\nTry 'fmt --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "unknown long option",
			Args:     []string{"--foo"},
			WantErr:  "fmt: unrecognized option '--foo'\nTry 'fmt --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a long option abbreviation is not recognized",
			Args:     []string{"--wid", "5"},
			WantErr:  "fmt: unrecognized option '--wid'\nTry 'fmt --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "missing width argument",
			Args:     []string{"-w"},
			WantErr:  "fmt: option requires an argument -- 'w'\nTry 'fmt --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "missing goal argument",
			Args:     []string{"-g"},
			WantErr:  "fmt: option requires an argument -- 'g'\nTry 'fmt --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "missing prefix argument",
			Args:     []string{"-p"},
			WantErr:  "fmt: option requires an argument -- 'p'\nTry 'fmt --help' for more information.\n",
			WantExit: 2,
		},
		{
			Name:     "a negative width",
			Args:     []string{"-w", "-1"},
			WantErr:  "fmt: invalid width: -1\n",
			WantExit: 1,
		},
		{
			Name:     "a non numeric width",
			Args:     []string{"-w", "x"},
			WantErr:  "fmt: invalid width: x\n",
			WantExit: 1,
		},
		{
			Name:     "a decimal width",
			Args:     []string{"-w", "4.5"},
			WantErr:  "fmt: invalid width: 4.5\n",
			WantExit: 1,
		},
		{
			Name:     "a non numeric goal",
			Args:     []string{"-g", "x"},
			WantErr:  "fmt: invalid goal: x\n",
			WantExit: 1,
		},
		{
			Name:     "a width above the maximum",
			Args:     []string{"-w", "2501"},
			WantErr:  "fmt: invalid width: 2501\n",
			WantExit: 1,
		},
		{
			Name:     "digits mixed with letters are not a width",
			Args:     []string{"-72x"},
			WantErr:  "fmt: invalid width: 72x\n",
			WantExit: 1,
		},
		{
			Name:     "an unsafe value is quoted in the diagnostic",
			Args:     []string{"-w", "4 5"},
			WantErr:  "fmt: invalid width: '4 5'\n",
			WantExit: 1,
		},
		{
			Name:     "a numeric error carries no try-help hint",
			Args:     []string{"-g", "4.5"},
			WantErr:  "fmt: invalid goal: 4.5\n",
			WantExit: 1,
		},
		{
			Name:     "the range diagnostic has no errno note",
			Args:     []string{"-w", "3000"},
			WantErr:  "fmt: invalid width: 3000\n",
			WantExit: 1,
		},
		{
			Name:     "a misplaced -WIDTH keeps the try-help hint",
			Args:     []string{"-c", "-72"},
			WantErr:  digitHint,
			WantExit: 1,
		},
		{
			Name:     "a numeric option after the first is rejected",
			Args:     []string{"-w", "10", "-72"},
			WantErr:  digitHint,
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunLongOptions(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:  "width with an attached value",
			Stdin: strings.NewReader("aaaa bbbb cccc\n"),
			Args:  []string{"--width=5"},
			Want:  "aaaa\nbbbb\ncccc\n",
		},
		{
			Name:  "width as a separate value",
			Stdin: strings.NewReader("aaaa bbbb cccc\n"),
			Args:  []string{"--width", "5"},
			Want:  "aaaa\nbbbb\ncccc\n",
		},
		{
			Name:  "goal and width",
			Stdin: strings.NewReader("aa bb cc dd ee\n"),
			Args:  []string{"--goal=3", "--width=10"},
			Want:  "aa bb\ncc dd ee\n",
		},
		{
			Name:  "split-only",
			Stdin: strings.NewReader("aaa\nbbb\n"),
			Args:  []string{"--split-only"},
			Want:  "aaa\nbbb\n",
		},
		{
			Name:  "uniform-spacing",
			Stdin: strings.NewReader("a  b\n"),
			Args:  []string{"--uniform-spacing"},
			Want:  "a b\n",
		},
		{
			Name:  "prefix",
			Stdin: strings.NewReader("XX a b\nYY\n"),
			Args:  []string{"--prefix=XX"},
			Want:  "XX a b\nYY\n",
		},
	}

	testutil.Run(t, New, tests)
}

func TestRunErrors(t *testing.T) {
	tests := []testutil.Case{
		{
			Name:     "missing file",
			FS:       testFS(),
			Args:     []string{"missing.txt"},
			WantErr:  "fmt: missing.txt: file does not exist\n",
			WantExit: 1,
		},
		{
			Name:     "directory operand",
			FS:       fsx.MemoryFS{"dir": {Mode: fs.ModeDir}},
			Args:     []string{"dir"},
			WantErr:  "fmt: dir: invalid argument\n",
			WantExit: 1,
		},
		{
			Name:     "zero-length file name",
			FS:       testFS(),
			Args:     []string{""},
			WantErr:  "fmt: invalid zero-length file name\n",
			WantExit: 1,
		},
		{
			Name:     "file operand without a file system",
			Args:     []string{"short.txt"},
			WantErr:  "fmt: short.txt: no file system available\n",
			WantExit: 1,
		},
		{
			Name:     "no standard input",
			WantErr:  "fmt: standard input: no standard input available\n",
			WantExit: 1,
		},
		{
			Name:     "standard input read error",
			Stdin:    testutil.ErrorReader{Err: errors.New("read failed")},
			WantErr:  "fmt: standard input: read failed\n",
			WantExit: 1,
		},
	}

	testutil.Run(t, New, tests)
}

// badFile fails on Close, and optionally on Read, counting the calls.
type badFile struct {
	fs.File
	readErr  error
	closeErr error
	closes   *int
}

func (b badFile) Read(p []byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	return b.File.Read(p)
}

func (b badFile) Close() error {
	if b.closes != nil {
		*b.closes++
	}
	return b.closeErr
}

// badFS hands out badFile values from an in-memory file system.
type badFS struct {
	fsx.MemoryFS
	readErr  error
	closeErr error
	closes   *int
}

func (b badFS) Open(name string) (fs.File, error) {
	f, err := b.MemoryFS.Open(name)
	if err != nil {
		return nil, err
	}
	return badFile{f, b.readErr, b.closeErr, b.closes}, nil
}

func TestRunClose(t *testing.T) {
	mem := fsx.MemoryFS{"x.txt": {Data: []byte("hello\n")}}
	wantOnce := func(n *int) func(*testing.T, *coreutils.Runtime) {
		return func(t *testing.T, _ *coreutils.Runtime) {
			if *n != 1 {
				t.Errorf("Close called %d times, want exactly one", *n)
			}
		}
	}
	var closed, failed, shadowed int
	tests := []testutil.Case{
		{
			Name: "a plain file closes exactly once",
			FS:   badFS{MemoryFS: mem, closes: &closed},
			Args: []string{"x.txt"},
			Want: "hello\n",
		},
		{
			Name: "a failing close is diagnosed after the output",
			FS: badFS{
				MemoryFS: mem, closeErr: errors.New("close failed"),
				closes: &failed,
			},
			Args:     []string{"x.txt"},
			Want:     "hello\n",
			WantErr:  "fmt: x.txt: close failed\n",
			WantExit: 1,
			Check:    wantOnce(&failed),
		},
		{
			Name: "a read error stays the primary one over the close",
			FS: badFS{
				MemoryFS: mem, readErr: errors.New("read failed"),
				closeErr: errors.New("close failed"), closes: &shadowed,
			},
			Args:     []string{"x.txt"},
			WantErr:  "fmt: x.txt: read failed\n",
			WantExit: 1,
			Check:    wantOnce(&shadowed),
		},
	}

	testutil.Run(t, New, tests)
	if closed != 1 {
		t.Errorf("Close called %d times on the plain file, want exactly one", closed)
	}
}

func TestRunDiagnosticOrder(t *testing.T) {
	out := new(bytes.Buffer)
	rt := &coreutils.Runtime{Stdout: out, Stderr: out, FS: testFS()}
	err := New(rt).Run(t.Context(), "one.txt", "missing.txt", "two.txt")

	if code := testutil.ExitCode(t, err); code != 1 {
		t.Fatalf("Run() exit code = %d, want 1 (error = %v)", code, err)
	}
	want := "hello\nfmt: missing.txt: file does not exist\nworld\n"
	if got := out.String(); got != want {
		t.Errorf("Run() output = %q, want %q", got, want)
	}
}

func TestRunWriteError(t *testing.T) {
	writeErr := errors.New("write failed")

	stderr := new(bytes.Buffer)
	rt := &coreutils.Runtime{
		Stdin:  strings.NewReader("hello\n"),
		Stdout: testutil.ErrorWriter{Err: writeErr},
		Stderr: stderr,
	}
	err := New(rt).Run(t.Context())

	if code := testutil.ExitCode(t, err); code != 1 {
		t.Fatalf("Run() exit code = %d, want 1 (error = %v)", code, err)
	}
	if !errors.Is(err, writeErr) {
		t.Errorf("errors.Is(Run(), writeErr) = false, want true (error = %v)", err)
	}
	if got := stderr.String(); got != "fmt: write error: write failed\n" {
		t.Errorf("Run() stderr = %q, want %q", got, "fmt: write error: write failed\n")
	}
}

func TestRunContext(t *testing.T) {
	t.Run("cancelled before running", func(t *testing.T) {
		testutil.Cancelled(t, New, strings.NewReader("hello\n"), nil)
	})

	t.Run("cancelled while reading the standard input", func(t *testing.T) {
		testutil.Cancelled(t, New, &testutil.CancelReader{}, nil)
	})

	t.Run("cancelled while filling a paragraph", func(t *testing.T) {
		data := []byte(strings.Repeat("word ", 5000))
		testutil.Cancelled(t, New, &testutil.CancelReader{Data: data}, nil)
	})
}

// countCtx cancels its context while the n-th Err report is asked for,
// letting a test observe a context done in the middle of a computation.
type countCtx struct {
	context.Context
	left   int
	cancel context.CancelFunc
}

func (c *countCtx) Err() error {
	if c.left > 0 {
		c.left--
		if c.left == 0 {
			c.cancel()
		}
	}
	return c.Context.Err()
}

func TestOptimizeContext(t *testing.T) {
	words := []word{
		{text: "aa", chars: 2, space: 1},
		{text: "bb", chars: 2, space: 1},
		{text: "cc", chars: 2, space: 1},
		{text: "dd", chars: 2, space: 1},
		{text: "ee", chars: 2},
	}
	opts := options{width: 75, goal: 70}

	t.Run("cancelled before optimizing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		f := &filler{ctx: ctx, opts: opts}
		if _, err := f.optimize(words, 0, 0, 0); !errors.Is(err, context.Canceled) {
			t.Errorf("optimize() error = %v, want context.Canceled", err)
		}
	})

	t.Run("cancelled midway", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cc := &countCtx{Context: ctx, left: 3, cancel: cancel}
		f := &filler{ctx: cc, opts: opts}
		if _, err := f.optimize(words, 0, 0, 0); !errors.Is(err, context.Canceled) {
			t.Fatalf("optimize() error = %v, want context.Canceled", err)
		}
		// The cancel fired on the third Err report, one check per word,
		// so optimize ran its checks and stopped on the way through.
		if cc.left != 0 {
			t.Errorf("optimize() stopped after %d Err reports, want 3", 3-cc.left)
		}
	})
}

func TestHelpVersion(t *testing.T) {
	testutil.HelpVersion(t, New, "fmt", usage)
}
