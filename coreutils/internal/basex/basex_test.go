package basex

import (
	"bytes"
	"encoding/base32"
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

func TestDecodePartial(t *testing.T) {
	tests := []struct {
		name          string
		codec         *Codec
		input         string
		ignoreGarbage bool
		want          string
		invalid       bool
	}{
		{"base64 incomplete group", &Base64, "aGVsbG8=YWJ", false, "helloab", true},
		{"base64 short padded group", &Base64, "aGVsbG=", false, "hell", true},
		{"base64 non-canonical trailing bits", &Base64, "aGVsbG9=", false, "hello", true},
		{"base64 garbage after partial group", &Base64, "aGVsbG8=YWJ!", false, "helloab", true},
		{"base64 ignore garbage joins group", &Base64, "aGVsbG8=Y!WJ", true, "helloab", true},
		{"base32 incomplete group", &Base32, "MZXW6Y", false, "foo", true},
		{"base32 short padded group", &Base32, "MZXW6Y=", false, "", true},
		{"base32 garbage after partial group", &Base32, "NBSWY!3DP", false, "hel", true},
		{"base32 valid unpadded group", &Base32, "MZXW6", false, "foo", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			err := test.codec.Decode(t.Context(), &out, bytes.NewReader([]byte(test.input)), test.ignoreGarbage)
			if got := out.String(); got != test.want {
				t.Errorf("Decode() output = %q, want %q", got, test.want)
			}
			if test.invalid && err != ErrInvalidInput {
				t.Errorf("Decode() error = %v, want ErrInvalidInput", err)
			}
			if !test.invalid && err != nil {
				t.Errorf("Decode() error = %v, want nil", err)
			}
		})
	}
}

func TestDecode32Batch(t *testing.T) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	src := make([]byte, 8*1024)
	seed := uint64(1)
	for i := range src {
		seed = seed*6364136223846793005 + 1442695040888963407
		src[i] = alphabet[seed>>59]
	}
	dst := make([]byte, len(src)/8*5)
	if !decode32Batch(dst, src) {
		t.Fatal("decode32Batch() = false, want true")
	}
	want := make([]byte, base32.StdEncoding.DecodedLen(len(src)))
	n, err := base32.StdEncoding.Decode(want, src)
	if err != nil {
		t.Fatalf("base32.Decode() error = %v, want nil", err)
	}
	if !bytes.Equal(dst, want[:n]) {
		t.Error("decode32Batch() output differs from encoding/base32")
	}
	for _, test := range []struct {
		name  string
		input string
	}{
		{"padded", "MZXW6==="},
		{"lowercase", "mzxw6ytb"},
		{"space", "MZXW6YT "},
		{"short", "MZXW6YT"},
		{"empty", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if decode32Batch(dst, []byte(test.input)) {
				t.Errorf("decode32Batch(%q) = true, want false", test.input)
			}
		})
	}
}
