//go:build linux || freebsd

package ctxio

import (
	"context"
	"io"
	"os"
)

// fileChunk bounds each kernel copy, so the context is checked between them.
var fileChunk int64 = 64 << 20

// copyFiles copies between two files in chunks through ReadFrom, which uses
// copy_file_range (or splice on Linux) for an *io.LimitedReader of an
// *os.File. Where the kernel can't, ReadFrom falls back to a 32 KiB copy.
func copyFiles(ctx context.Context, dst io.Writer, src io.Reader) (int64, bool, error) {
	df, ok := dst.(*os.File)
	if !ok {
		return 0, false, nil
	}
	sf, ok := src.(*os.File)
	if !ok {
		return 0, false, nil
	}
	var written int64
	for {
		if err := ctx.Err(); err != nil {
			return written, true, err
		}
		n, err := df.ReadFrom(&io.LimitedReader{R: sf, N: fileChunk})
		written += n
		if err != nil || n < fileChunk {
			return written, true, err
		}
	}
}
