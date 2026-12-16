//go:build linux || freebsd

package ctxio

import (
	"context"
	"errors"
	"os"
	"testing"
)

// errAfter reports no error for its first n Err calls, then
// context.Canceled.
type errAfter struct {
	context.Context
	n int
}

func (c *errAfter) Err() error {
	if c.n > 0 {
		c.n--
		return nil
	}
	return context.Canceled
}

func TestCopyFilesCancel(t *testing.T) {
	defaultChunk := fileChunk
	fileChunk = 64 << 10
	t.Cleanup(func() { fileChunk = defaultChunk })
	tests := []struct {
		name   string
		checks int
		want   int64
	}{
		{name: "before the first chunk", checks: 1, want: 0},
		{name: "after the first chunk", checks: 2, want: fileChunk},
		{name: "after the second chunk", checks: 3, want: 2 * fileChunk},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, dst := openFiles(t, nil)
			if err := os.Truncate(src.Name(), 3*fileChunk); err != nil {
				t.Fatal(err)
			}
			n, err := Copy(&errAfter{Context: t.Context(), n: tt.checks}, dst, src)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Copy() error = %v, want context.Canceled", err)
			}
			if n != tt.want {
				t.Errorf("Copy() = %d bytes, want %d", n, tt.want)
			}
		})
	}
}
