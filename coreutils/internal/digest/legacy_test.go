package digest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"charm.land/turtle/coreutils/internal/testutil"
)

// The checksums and the counts are the ones GNU coreutils 9.7 prints for these
// inputs, whose sizes cover an exact multiple of each block and a partial one.
func TestLegacy(t *testing.T) {
	tests := []struct {
		name   string
		legacy Legacy
		data   string
		want   uint32
		blocks uint64
		padded bool
	}{
		{name: "bsd of nothing", legacy: BSD, data: "", want: 0, blocks: 0, padded: true},
		{name: "bsd of abc", legacy: BSD, data: "abc", want: 16556, blocks: 1, padded: true},
		{name: "bsd of a binary input", legacy: BSD, data: "\x00\xff\x80abc", want: 12492, blocks: 1, padded: true},
		{name: "bsd of an exact kilobyte", legacy: BSD, data: strings.Repeat("a", 1024), want: 65409, blocks: 1, padded: true},
		{name: "bsd rounds a byte over up", legacy: BSD, data: strings.Repeat("a", 1025), want: 33, blocks: 2, padded: true},
		{name: "sysv of nothing", legacy: SysV, data: "", want: 0, blocks: 0},
		{name: "sysv of abc", legacy: SysV, data: "abc", want: 294, blocks: 1},
		{name: "sysv of a binary input", legacy: SysV, data: "\x00\xff\x80abc", want: 677, blocks: 1},
		{name: "sysv of an exact block", legacy: SysV, data: strings.Repeat("a", 512), want: 49664, blocks: 1},
		{name: "sysv rounds a byte over up", legacy: SysV, data: strings.Repeat("a", 513), want: 49761, blocks: 2},
		{name: "sysv counts the kilobyte twice", legacy: SysV, data: strings.Repeat("a", 1025), want: 33890, blocks: 3},
		{name: "bsd across the read chunks", legacy: BSD, data: strings.Repeat("\xff", 100000), want: 65255, blocks: 98, padded: true},
		{name: "sysv across the read chunks", legacy: SysV, data: strings.Repeat("\xff", 100000), want: 6885, blocks: 196},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sum, size, err := test.legacy.Sum(t.Context(), strings.NewReader(test.data))
			if err != nil {
				t.Fatalf("Sum() error = %v", err)
			}
			if sum != test.want {
				t.Errorf("Sum() = %d, want %d", sum, test.want)
			}
			if got := test.legacy.Blocks(size); got != test.blocks {
				t.Errorf("Blocks(%d) = %d, want %d", size, got, test.blocks)
			}
			if got := test.legacy.Padded; got != test.padded {
				t.Errorf("Padded = %v, want %v", got, test.padded)
			}
		})
	}
}

func TestStream(t *testing.T) {
	t.Run("the bytes it reads", func(t *testing.T) {
		var got strings.Builder
		size, err := Stream(t.Context(), strings.NewReader("hello"), func(b []byte) {
			got.Write(b)
		})
		if err != nil {
			t.Fatalf("Stream() error = %v", err)
		}
		if got.String() != "hello" || size != 5 {
			t.Errorf("Stream() = %q and %d, want %q and 5", got.String(), size, "hello")
		}
	})

	t.Run("a read error", func(t *testing.T) {
		boom := errors.New("boom")
		if _, err := Stream(t.Context(), testutil.ErrorReader{Err: boom}, func([]byte) {}); !errors.Is(err, boom) {
			t.Errorf("Stream() error = %v, want %v", err, boom)
		}
	})

	t.Run("a done context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Stream(ctx, strings.NewReader("hello"), func([]byte) {}); !errors.Is(err, context.Canceled) {
			t.Errorf("Stream() error = %v, want context.Canceled", err)
		}
	})
}

// cutReader ends the input with an error of its own which has io.EOF in its
// chain, as a reader which knows the input was cut short does.
type cutReader struct {
	data string
	err  error
}

// Read implements io.Reader.
func (r cutReader) Read(p []byte) (int, error) {
	return copy(p, r.data), r.err
}

// TestStreamWrappedEOF keeps an error which merely holds io.EOF from passing
// for the end of the input, which would print a checksum of truncated data.
func TestStreamWrappedEOF(t *testing.T) {
	joined := errors.Join(io.EOF, io.ErrUnexpectedEOF)
	wrapped := fmt.Errorf("input cut short: %w", io.EOF)

	tests := []struct {
		name string
		err  error
		data string
	}{
		{name: "joined after the bytes", err: joined, data: "abc"},
		{name: "joined before any byte", err: joined},
		{name: "wrapped after the bytes", err: wrapped, data: "abc"},
		{name: "wrapped before any byte", err: wrapped},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r := cutReader{data: test.data, err: test.err}
			if _, err := Stream(t.Context(), r, func([]byte) {}); !errors.Is(err, test.err) {
				t.Errorf("Stream() error = %v, want %v", err, test.err)
			}
			for _, l := range []Legacy{BSD, SysV} {
				if _, _, err := l.Sum(t.Context(), r); !errors.Is(err, test.err) {
					t.Errorf("Legacy.Sum() error = %v, want %v", err, test.err)
				}
			}
			if _, err := testSHA256.digestStream(t.Context(), r, 0); !errors.Is(err, test.err) {
				t.Errorf("digestStream() error = %v, want %v", err, test.err)
			}
		})
	}
}
