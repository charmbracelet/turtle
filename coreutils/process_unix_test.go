//go:build !windows

package coreutils

import (
	"runtime"
	"syscall"
	"testing"
)

func TestSystemRuntimeUmask(t *testing.T) {
	if runtime.GOOS != "linux" {
		// Elsewhere the mask is read once, so a later change isn't seen.
		t.Skip("the process umask is only read on each runtime on Linux")
	}
	old := syscall.Umask(0o027)
	defer syscall.Umask(old)

	if got := SystemRuntime("").Umask; got != 0o027 {
		t.Errorf("Umask = %04o, want 0027", got)
	}
}
