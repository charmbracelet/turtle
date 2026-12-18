//go:build windows

package stdopts

import (
	"os"
	"syscall"
	"testing"
)

func TestIsBrokenPipeWindows(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"ERROR_BROKEN_PIPE", syscall.ERROR_BROKEN_PIPE, true},
		{"wrapped ERROR_BROKEN_PIPE", &os.PathError{Op: "write", Path: "|1", Err: syscall.ERROR_BROKEN_PIPE}, true},
		{"ERROR_NO_DATA", errorNoData, true},
		{"wrapped ERROR_NO_DATA", &os.PathError{Op: "write", Path: "|1", Err: errorNoData}, true},
		{"ERROR_ACCESS_DENIED", syscall.ERROR_ACCESS_DENIED, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsBrokenPipe(tt.err); got != tt.want {
				t.Errorf("IsBrokenPipe(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
