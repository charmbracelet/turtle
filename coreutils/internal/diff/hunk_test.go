package diff

import (
	"strings"
	"testing"
)

func TestWriteHunkUnified(t *testing.T) {
	t.Run("reversing leaves the original intact", func(t *testing.T) {
		const original = "@@ -2 +4 @@\n-before\n+after\n\\ No newline at end of file\n"
		patches, err := ParseUnified("--- a\n+++ b\n" + original)
		if err != nil {
			t.Fatal(err)
		}
		reversed := Reverse(patches[0])
		var out strings.Builder
		for _, p := range []Patch{reversed, patches[0]} {
			if err := WriteHunk(&out, p.Hunks[0], UnifiedPatch); err != nil {
				t.Fatal(err)
			}
		}
		const want = "@@ -4 +2 @@\n-after\n\\ No newline at end of file\n+before\n" + original
		if got := out.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("unpaired context on the new side", func(t *testing.T) {
		h := Hunk{ToLine: 1, New: []HunkLine{{Kind: ContextLine, Content: "tail"}}}
		var out strings.Builder
		if err := WriteHunk(&out, h, UnifiedPatch); err != nil {
			t.Fatal(err)
		}
		if got, want := out.String(), "@@ -0,0 +1 @@\n tail\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}
