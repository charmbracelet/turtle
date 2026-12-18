package basex

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/output"
)

// countWriter counts the writes it gets.
type countWriter struct {
	bytes.Buffer
	writes int
}

func (w *countWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(p)
}

func TestEncodeWrap(t *testing.T) {
	src := make([]byte, 2*chunkSize+7)
	for i := range src {
		src[i] = byte(i * 31)
	}
	tests := []struct {
		name string
		size int
		wrap int
	}{
		{"empty", 0, 76},
		{"one line", 57, 76},
		{"partial line", 58, 76},
		{"one column", 100, 1},
		{"a chunk", chunkSize, 76},
		{"past a chunk", chunkSize + 1, 76},
		{"several chunks", len(src), 76},
		{"lines across chunks", len(src), 1000},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var want bytes.Buffer
			enc := base64.StdEncoding.EncodeToString(src[:test.size])
			for len(enc) > 0 {
				n := min(test.wrap, len(enc))
				want.WriteString(enc[:n] + "\n")
				enc = enc[n:]
			}

			out := new(countWriter)
			w := output.Stdout(&coreutils.Runtime{Stdout: out}, "base64")
			if err := Base64.Encode(t.Context(), w, bytes.NewReader(src[:test.size]), test.wrap); err != nil {
				t.Fatalf("Encode() error = %v, want nil", err)
			}
			if err := w.Flush(); err != nil {
				t.Fatalf("Flush() error = %v, want nil", err)
			}
			if !bytes.Equal(out.Bytes(), want.Bytes()) {
				t.Errorf("Encode() = %q, want %q", out.Bytes(), want.Bytes())
			}
			// The lines reach the output in blocks of the buffer.
			const block = 32 * 1024
			if limit := (want.Len() + block - 1) / block; out.writes > limit {
				t.Errorf("Encode() took %d writes, want at most %d", out.writes, limit)
			}
		})
	}
}

func TestParseWrap(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int
	}{
		{"plain", "5", 5},
		{"zero", "0", 0},
		{"leading space", " 5", 5},
		{"leading tab", "\t5", 5},
		{"leading newline", "\n5", 5},
		{"leading vertical tab", "\v5", 5},
		{"leading form feed", "\f5", 5},
		{"leading carriage return", "\r5", 5},
		{"several leading blanks", " \t\n 5", 5},
		{"leading plus", " +5", 5},
		{"leading negative zero", " -0", 0},
		{"bigger than an int", " 99999999999999999999999", 0},
		{"invalid trailing space", "5 ", -1},
		{"invalid surrounding spaces", " 5 ", -1},
		{"invalid blanks only", " \t ", -1},
		{"invalid empty", "", -1},
		{"invalid negative", "-1", -1},
		{"invalid negative overflowing an int", " -99999999999999999999999", -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseWrap(test.value)
			if test.want < 0 {
				if err == nil || err.Error() != fmt.Sprintf("invalid wrap size: '%s'", test.value) {
					t.Fatalf("parseWrap(%q) error = %v, want invalid wrap size", test.value, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseWrap(%q) error = %v, want nil", test.value, err)
			}
			if got != test.want {
				t.Errorf("parseWrap(%q) = %d, want %d", test.value, got, test.want)
			}
		})
	}
}
