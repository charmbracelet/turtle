//go:build !linux && !freebsd

package ctxio

import (
	"context"
	"io"
)

func copyFiles(context.Context, io.Writer, io.Reader) (int64, bool, error) {
	return 0, false, nil
}
