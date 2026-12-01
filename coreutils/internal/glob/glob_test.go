package glob

import "testing"

func TestCompile(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		text    string
		want    bool
	}{
		{name: "star", pattern: "*.go", text: "main.go", want: true},
		{name: "star needs the suffix", pattern: "*.go", text: "main.c", want: false},
		{name: "star matches a newline", pattern: "a*b", text: "a\nb", want: true},
		{name: "question mark", pattern: "a?c", text: "abc", want: true},
		{name: "question mark matches a newline", pattern: "a?c", text: "a\nc", want: true},
		{name: "question mark needs one character", pattern: "a?c", text: "ac", want: false},
		{name: "bracket set", pattern: "[ab]", text: "b", want: true},
		{name: "bracket set misses", pattern: "[ab]", text: "c", want: false},
		{name: "negated bracket matches other", pattern: "[!a]*", text: "b.txt", want: true},
		{name: "negated bracket excludes member", pattern: "[!a]*", text: "a.txt", want: false},
		{name: "negated bracket excludes bang", pattern: "[!a]*", text: "!x", want: true},
		{name: "negated bracket with literal close", pattern: "[!]]x", text: "ax", want: true},
		{name: "negated bracket keeps literal close out", pattern: "[!]]x", text: "]x", want: false},
		{name: "caret negation", pattern: "[^a]*", text: "b", want: true},
		{name: "caret negation excludes member", pattern: "[^a]*", text: "a", want: false},
		{name: "leading close is a member", pattern: "[]a]", text: "]", want: true},
		{name: "bang alone is a member when not leading", pattern: "[a!]", text: "!", want: true},
		{name: "unterminated negated bracket", pattern: "[!a", text: "[!a", want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			re, err := Compile(test.pattern, false)
			if err != nil {
				t.Fatalf("Compile(%q) error = %v", test.pattern, err)
			}
			if got := re.MatchString(test.text); got != test.want {
				t.Errorf("Compile(%q).MatchString(%q) = %v, want %v", test.pattern, test.text, got, test.want)
			}
		})
	}
}
