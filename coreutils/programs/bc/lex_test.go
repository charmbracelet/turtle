package bc

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestLexerStopsOnContext(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{name: "a huge number", src: strings.Repeat("1", 4*maxString)},
		{name: "a huge string", src: "\"" + strings.Repeat("a", 4*maxString)},
		{name: "an unterminated comment", src: "/*" + strings.Repeat("*", 4*maxString)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			l := newLexer(ctx, strings.NewReader(test.src))
			for range 8 {
				if tok := l.next(); tok.kind == tokEOF {
					break
				}
			}
			if !errors.Is(l.err, context.Canceled) {
				t.Errorf("lexer error = %v, want context.Canceled", l.err)
			}
		})
	}
}

func TestLexerTokens(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		kinds []tokenKind
		texts []string
	}{
		{
			name:  "a compound assignment",
			src:   "a^=2",
			kinds: []tokenKind{tokLetter, tokAssign, tokNumber},
			texts: []string{"a", "^=", "2"},
		},
		{
			name:  "the longest token wins",
			src:   "a+++b",
			kinds: []tokenKind{tokLetter, tokIncrDecr, tokPunct, tokLetter},
			texts: []string{"a", "++", "+", "b"},
		},
		{
			name:  "keywords hold the letters apart from them",
			src:   "iffy",
			kinds: []tokenKind{tokLetter, tokLetter, tokLetter, tokLetter},
			texts: []string{"i", "f", "f", "y"},
		},
		{
			name:  "a string keeps its escapes",
			src:   "\"a\\tb\"",
			kinds: []tokenKind{tokString},
			texts: []string{"a\\tb"},
		},
		{
			name:  "a line continuation joins a number",
			src:   "12\\\n34",
			kinds: []tokenKind{tokNumber},
			texts: []string{"1234"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			l := newLexer(t.Context(), strings.NewReader(test.src))
			for i, want := range test.kinds {
				tok := l.next()
				if tok.kind != want {
					t.Fatalf("token %d kind = %v, want %v (%q)", i, tok.kind, want, tok.text)
				}
				if test.texts != nil && tok.text != test.texts[i] {
					t.Errorf("token %d text = %q, want %q", i, tok.text, test.texts[i])
				}
			}
		})
	}
}

func TestQuoteTextEscapes(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "?", want: "'?'"},
		{in: "\x00", want: "'\\x00'"},
		{in: "\x1b[0m", want: "'\\x1b[0m'"},
		{in: "\xff", want: "'\\xff'"},
	}
	for _, test := range tests {
		if got := quoteText(test.in); got != test.want {
			t.Errorf("quoteText(%q) = %s, want %s", test.in, got, test.want)
		}
	}
}
