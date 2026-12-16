//go:build !windows

package coreutils

import (
	"errors"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
)

// osProcessAlive reports whether the process with the given ID exists, as
// kill(pid, 0) does.
func osProcessAlive(pid int) bool {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = proc.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

// osUmask returns the file mode creation mask of the process. It's read from
// /proc when available, which doesn't change it, so a mask changed at runtime
// is seen there.
func osUmask() fs.FileMode {
	if !noProcUmask.Load() {
		mask, err := procUmask()
		if err == nil {
			return mask
		}
		// Transient errors, like running out of file descriptors, don't
		// disable /proc for later runtimes.
		// EACCES (hidepid, sandboxes) deliberately keeps retrying too.
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, errNoProcUmask) {
			noProcUmask.Store(true)
		}
	}
	return syscallUmask()
}

// noProcUmask is set once /proc is known not to have the mask, so systems
// without it don't look for it on every runtime.
var noProcUmask atomic.Bool

var errNoProcUmask = errors.New("no umask in /proc/self/status")

// procUmask reads the Umask line of /proc/self/status. It's read with raw
// syscalls, as it's done for every runtime and os.File costs a few µs more.
func procUmask() (fs.FileMode, error) {
	fd, err := syscall.Open("/proc/self/status", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return 0, err
	}
	defer syscall.Close(fd)
	// The Umask line comes right after Name, so the start of the file is
	// enough.
	var buf [4096]byte
	n := 0
	for n < len(buf) {
		m, err := syscall.Read(fd, buf[n:])
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if m == 0 {
			break
		}
		n += m
	}
	mask, ok := parseUmask(buf[:n])
	if !ok {
		return 0, errNoProcUmask
	}
	return mask, nil
}

// syscallUmask reads the mask by setting it to zero and restoring it, which
// briefly affects the files other goroutines create, so it's done only once.
var syscallUmask = sync.OnceValue(func() fs.FileMode {
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	return fs.FileMode(mask)
})
