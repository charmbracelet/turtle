package ctxio

import (
	"context"
	"io"
	"sync"
)

const bufSize = 1 << 20

var bufPool = sync.Pool{New: func() any { return new([bufSize]byte) }}

// Copy copies src to dst until EOF through a large buffer, stopping with the
// context error once ctx is done. It returns the number of bytes written.
func Copy(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if n, ok, err := copyFiles(ctx, dst, src); ok {
		return n, err
	}
	buf := bufPool.Get().(*[bufSize]byte)
	defer bufPool.Put(buf)
	// Hide dst's ReadFrom so io.CopyBuffer uses buf.
	return io.CopyBuffer(struct{ io.Writer }{dst}, NewReader(ctx, src), buf[:])
}
