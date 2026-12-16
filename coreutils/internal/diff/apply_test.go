package diff

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// refApply is the straightforward Apply, splicing a copy of every line per
// hunk, which the linear one must match.
func refApply(a Applier, lines []string, hunks []Hunk) ([]string, []Outcome) {
	out := slices.Clone(lines)
	outcomes := make([]Outcome, len(hunks))
	offset, delta := 0, 0
	for i, h := range hunks {
		g := &gapLines{tail: out}
		pos, fuzz, ok := a.find(g, h, offset+delta)
		if !ok {
			if a.appliedAlready(g, h) {
				outcomes[i].Already = true
			} else {
				outcomes[i].Failed = true
			}
			continue
		}
		offset = pos - delta - statedPos(h)
		old := h.Old[fuzz : len(h.Old)-fuzz]
		var next []string
		next = append(next, out[:pos]...)
		for _, l := range h.New[fuzz : len(h.New)-fuzz] {
			line := l.Content
			if !l.NoNewline {
				line += "\n"
			}
			next = append(next, line)
		}
		out = append(next, out[pos+len(old):]...)
		delta += len(h.New) - len(h.Old)
		outcomes[i] = Outcome{Offset: offset, Line: pos + 1, Fuzz: fuzz}
	}
	return out, outcomes
}

func TestApply(t *testing.T) {
	base := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"
	tests := []struct {
		name  string
		file  string
		patch string
		want  string
	}{
		{
			name:  "in order",
			file:  base,
			patch: "@@ -1,3 +1,3 @@\n 1\n-2\n+two\n 3\n@@ -9,3 +9,4 @@\n 9\n-10\n+ten\n+ten2\n 11\n",
			want:  "1\ntwo\n3\n4\n5\n6\n7\n8\n9\nten\nten2\n11\n12\n",
		},
		{
			name:  "landing before an earlier hunk",
			file:  base,
			patch: "@@ -9,3 +9,3 @@\n 9\n-10\n+ten\n 11\n@@ -1,3 +1,2 @@\n 1\n-2\n 3\n",
			want:  "1\n3\n4\n5\n6\n7\n8\n9\nten\n11\n12\n",
		},
		{
			name:  "offset",
			file:  "x\nx\n" + base,
			patch: "@@ -4,3 +4,3 @@\n 4\n-5\n+five\n 6\n",
			want:  "x\nx\n1\n2\n3\n4\nfive\n6\n7\n8\n9\n10\n11\n12\n",
		},
		{
			name:  "fuzz",
			file:  strings.Replace(base, "4\n", "four\n", 1),
			patch: "@@ -4,5 +4,5 @@\n 4\n 5\n-6\n+six\n 7\n 8\n",
			want:  "1\n2\n3\nfour\n5\nsix\n7\n8\n9\n10\n11\n12\n",
		},
		{
			name:  "failed and applied",
			file:  base,
			patch: "@@ -1,2 +1,2 @@\n-nope\n+n\n 2\n@@ -12 +12 @@\n-12\n+twelve\n",
			want:  "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\ntwelve\n",
		},
		{
			name:  "no newline at end",
			file:  "a\nb",
			patch: "@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+c\n\\ No newline at end of file\n",
			want:  "a\nc",
		},
		{
			name:  "deleting everything",
			file:  "a\nb\n",
			patch: "@@ -1,2 +0,0 @@\n-a\n-b\n",
			want:  "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			patches, err := ParseUnified(test.patch)
			if err != nil {
				t.Fatal(err)
			}
			lines := SplitLines([]byte(test.file))
			got, outcomes := Applier{}.Apply(lines, patches[0].Hunks)
			if s := strings.Join(got, ""); s != test.want {
				t.Errorf("Apply() = %q, want %q", s, test.want)
			}
			ref, refOutcomes := refApply(Applier{}, lines, patches[0].Hunks)
			if !slices.Equal(got, ref) || !slices.Equal(outcomes, refOutcomes) {
				t.Errorf("Apply() = %q %+v, reference %q %+v", got, outcomes, ref, refOutcomes)
			}
			if s := strings.Join(lines, ""); s != test.file {
				t.Errorf("Apply() changed its input to %q", s)
			}
		})
	}
}

func TestApplyRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		a := make([]string, r.IntN(80))
		for j := range a {
			a[j] = strconv.Itoa(r.IntN(6)) + "\n"
		}
		b := slices.Clone(a)
		for range r.IntN(10) + 1 {
			k := r.IntN(len(b) + 1)
			if r.IntN(2) == 0 && k < len(b) {
				b = slices.Delete(b, k, k+1)
			} else {
				b = slices.Insert(b, k, "n"+strconv.Itoa(i)+"\n")
			}
		}
		var w strings.Builder
		if err := Unified(&w, File{Label: "a"}, File{Label: "b"}, a, b, Lines(a, b, nil), r.IntN(3)); err != nil {
			t.Fatal(err)
		}
		patches, err := ParseUnified(w.String())
		if err != nil || len(patches) == 0 {
			continue
		}
		hunks := patches[0].Hunks
		target := a
		if r.IntN(2) == 0 {
			target = append([]string{"x\n", "x\n"}, a...)
		}
		if r.IntN(2) == 0 {
			r.Shuffle(len(hunks), func(i, j int) { hunks[i], hunks[j] = hunks[j], hunks[i] })
		}
		got, outcomes := Applier{}.Apply(target, hunks)
		ref, refOutcomes := refApply(Applier{}, target, hunks)
		if !slices.Equal(got, ref) || !slices.Equal(outcomes, refOutcomes) {
			t.Fatalf("case %d: Apply() = %q %+v, reference %q %+v", i, got, outcomes, ref, refOutcomes)
		}
	}
}
