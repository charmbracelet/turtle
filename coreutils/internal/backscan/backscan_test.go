package backscan

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// scan returns the records found by File, or by Data without file, joined,
// as tac writes them.
func scan(t *testing.T, data []byte, file bool, sep string, before bool) string {
	t.Helper()
	var out []byte
	emit := func(record []byte) error {
		out = append(out, record...)
		return nil
	}
	var err error
	fn := "Data"
	if file {
		fn = "File"
		err = File(t.Context(), bytes.NewReader(data), int64(len(data)), []byte(sep), before, emit)
	} else {
		err = Data(t.Context(), data, []byte(sep), before, emit)
	}
	if err != nil {
		t.Fatalf("%s() error = %v", fn, err)
	}
	return string(out)
}

// withBlockSize sets the block size for the rest of the test.
func withBlockSize(t *testing.T, size int) {
	old := blockSize
	blockSize = size
	t.Cleanup(func() { blockSize = old })
}

func TestRecords(t *testing.T) {
	long := strings.Repeat("x", 50)
	tests := []struct {
		Name   string
		Data   string
		Sep    string
		Before bool
		Want   string
	}{
		{"newlines", "a\nb\nc\n", "\n", false, "c\nb\na\n"},
		{"no trailing separator", "a\nbb\nccc", "\n", false, "cccbb\na\n"},
		{"separators only", "\n\n\n", "\n", false, "\n\n\n"},
		{"empty", "", "\n", false, ""},
		{"a record longer than the blocks", long + "\ny\n", "\n", false, "y\n" + long + "\n"},
		{"a single long record", long, "\n", false, long},
		{"newlines before", "a\nb\nc\n", "\n", true, "\n\nc\nba"},
		{"multi-byte separator", "xxabyyabzz", "ab", false, "zzyyabxxab"},
		{"multi-byte separator before", "xxabyyabzz", "ab", true, "abzzabyyxx"},
		{"overlapping separators match right-aligned", "xaaay", "aa", true, "aayxa"},
		{"separators back to back", "1abab2abab", "abab", false, "2abab1abab"},
		{"long separator", "a<--->b<--->c", "<--->", false, "cb<--->a<--->"},
		{"long separator before", "a<--->b<--->c", "<--->", true, "<--->c<--->ba"},
		{"long records and separator", long + "<--->" + long + "<--->", "<--->", false, long + "<--->" + long + "<--->"},
	}

	for _, size := range []int{1, 2, 3, 4, 5, 7, 64 * 1024} {
		for _, test := range tests {
			t.Run(fmt.Sprintf("%s/block %d", test.Name, size), func(t *testing.T) {
				withBlockSize(t, size)
				data := []byte(test.Data)
				if got := scan(t, data, true, test.Sep, test.Before); got != test.Want {
					t.Errorf("file: got %q, want %q", got, test.Want)
				}
				if got := scan(t, data, false, test.Sep, test.Before); got != test.Want {
					t.Errorf("data: got %q, want %q", got, test.Want)
				}
			})
		}
	}
}

// TestRecordsRandom compares reading files backwards by blocks with the
// separator search over the whole input.
func TestRecordsRandom(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		size := 1 + rnd.IntN(16)
		sep := []string{"\n", "ab", "aba", "aaa", "abcab"}[rnd.IntN(5)]
		data := make([]byte, rnd.IntN(80))
		for j := range data {
			data[j] = "ab\nc"[rnd.IntN(4)]
		}
		before := rnd.IntN(2) == 0
		want := reference(data, []byte(sep), before)
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			withBlockSize(t, size)
			if got := scan(t, data, true, sep, before); got != want {
				t.Errorf("File(%q, %q, before %v, block %d) = %q, want %q", data, sep, before, size, got, want)
			}
		})
	}
}

// reference reverses the records of data searching the whole input.
func reference(data, sep []byte, before bool) string {
	var out []byte
	end := len(data)
	for limit := len(data); ; {
		j := bytes.LastIndex(data[:limit], sep)
		if j < 0 {
			break
		}
		cut := j + len(sep)
		if before {
			cut = j
		}
		out = append(out, data[cut:end]...)
		end, limit = cut, j
	}
	return string(append(out, data[:end]...))
}

func TestRecordsEach(t *testing.T) {
	withBlockSize(t, 2)
	data := []byte("a\nbb\n\nccc\n")
	var got []string
	err := File(t.Context(), bytes.NewReader(data), int64(len(data)), []byte("\n"), false, func(record []byte) error {
		got = append(got, string(record))
		return nil
	})
	if err != nil {
		t.Fatalf("File() error = %v", err)
	}
	want := []string{"", "ccc\n", "\n", "bb\n", "a\n"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("File() = %q, want %q", got, want)
	}
}

func TestRecordsStop(t *testing.T) {
	t.Run("an emit error stops the scan", func(t *testing.T) {
		withBlockSize(t, 1)
		stop := errors.New("stop")
		data := []byte("a\nb\nc\n")
		calls := 0
		err := File(t.Context(), bytes.NewReader(data), int64(len(data)), []byte("\n"), false, func([]byte) error {
			calls++
			if calls == 2 {
				return stop
			}
			return nil
		})
		if !errors.Is(err, stop) || calls != 2 {
			t.Errorf("File() = %v after %d calls, want %v after 2", err, calls, stop)
		}
	})

	t.Run("a done context stops the scan", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := Data(ctx, []byte("a\nb\n"), []byte("\n"), false, func([]byte) error { return nil })
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Data() error = %v, want %v", err, context.Canceled)
		}
	})
}

func TestEmptySeparatorPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Data() with an empty separator did not panic")
		}
	}()
	_ = Data(t.Context(), []byte("a"), nil, false, func([]byte) error { return nil })
}
