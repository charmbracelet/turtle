//go:build windows

package stdopts

import (
	"errors"
	"io"
	"syscall"
)

// errorNoData is Windows ERROR_NO_DATA (232), returned when writing to a pipe
// whose read end has been closed.
const errorNoData syscall.Errno = 232

// IsBrokenPipe reports whether err indicates writing to a pipe whose read end
// has been closed.
func IsBrokenPipe(err error) bool {
	return errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, syscall.ERROR_BROKEN_PIPE) ||
		errors.Is(err, errorNoData)
}
