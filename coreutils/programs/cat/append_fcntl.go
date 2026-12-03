//go:build linux || darwin || freebsd

package cat

import (
	"io"
	"os"
	"syscall"
)

// appendMode reports whether w is a file opened for appending, and whether
// that could be told.
func appendMode(w io.Writer) (appending, known bool) {
	f, ok := w.(*os.File)
	if !ok {
		return false, false
	}
	conn, err := f.SyscallConn()
	if err != nil {
		return false, false
	}
	var flags uintptr
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		flags, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, syscall.F_GETFL, 0)
	}); err != nil || errno != 0 {
		return false, false
	}
	return flags&syscall.O_APPEND != 0, true
}
