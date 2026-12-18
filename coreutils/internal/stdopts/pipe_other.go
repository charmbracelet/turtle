//go:build !windows

package stdopts

import (
	"errors"
	"io"
	"syscall"
)

// IsBrokenPipe reports whether err indicates writing to a pipe whose read end
// has been closed.
func IsBrokenPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe)
}
