package shcoreutils

import (
	"io"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

func BenchmarkExecHandler(b *testing.B) {
	for _, test := range []struct {
		name   string
		script string
	}{
		{"interp builtin", "true"},
		{"utility", "basename a/b"},
		{"utility reading env", "printenv HOME"},
	} {
		b.Run(test.name, func(b *testing.B) {
			r, err := interp.New(
				interp.Dir(b.TempDir()),
				interp.StdIO(nil, io.Discard, io.Discard),
				interp.ExecHandlers(New()),
			)
			if err != nil {
				b.Fatal(err)
			}
			program, err := syntax.NewParser().Parse(strings.NewReader(test.script), "")
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := r.Run(b.Context(), program); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
