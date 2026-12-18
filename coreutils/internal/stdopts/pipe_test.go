package stdopts

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
)

func TestIsBrokenPipe(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain string broken pipe", errors.New("broken pipe"), false},
		{"disk full", errors.New("no space left on device"), false},
		{"EPIPE", syscall.EPIPE, true},
		{"wrapped EPIPE path error", &os.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE}, true},
		{"io.ErrClosedPipe", io.ErrClosedPipe, true},
		{"wrapped io.ErrClosedPipe", fmt.Errorf("flush: %w", io.ErrClosedPipe), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsBrokenPipe(tt.err); got != tt.want {
				t.Errorf("IsBrokenPipe(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestReportWriteError(t *testing.T) {
	diskFull := errors.New("disk full")
	epipePath := &os.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE}

	tests := []struct {
		name       string
		err        error
		code       int
		format     string
		wantNil    bool
		wantCode   int
		wantStderr string
	}{
		{
			name:    "nil error",
			err:     nil,
			code:    1,
			wantNil: true,
		},
		{
			name:       "regular write error",
			err:        diskFull,
			code:       2,
			wantCode:   2,
			wantStderr: "prog: write error: disk full\n",
		},
		{
			name:       "custom format regular error",
			err:        diskFull,
			code:       1,
			format:     "error writing 'out': %v",
			wantCode:   1,
			wantStderr: "prog: error writing 'out': disk full\n",
		},
		{
			name:     "EPIPE stays silent and exits 141",
			err:      epipePath,
			code:     2,
			wantCode: 141,
		},
		{
			name:     "io.ErrClosedPipe stays silent and exits 141",
			err:      io.ErrClosedPipe,
			code:     3,
			wantCode: 141,
		},
		{
			name:     "custom format broken pipe stays silent and exits 141",
			err:      epipePath,
			code:     1,
			format:   "error writing 'out': %v",
			wantCode: 141,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			rt := &coreutils.Runtime{Stderr: &stderr}
			var got error
			if tt.format != "" {
				got = ReportWriteErrorf(rt, "prog", tt.code, tt.err, tt.format, tt.err)
			} else {
				got = ReportWriteError(rt, "prog", tt.code, tt.err)
			}
			if tt.wantNil {
				if got != nil || stderr.Len() != 0 {
					t.Errorf("got (%v, stderr=%q), want (nil, empty)", got, stderr.String())
				}
				return
			}
			exitErr, ok := errors.AsType[*coreutils.ExitError](got)
			if !ok || exitErr.Code != tt.wantCode {
				t.Errorf("got %v, want exit code %d", got, tt.wantCode)
			}
			if !errors.Is(got, tt.err) {
				t.Errorf("got %v, want it wrapping %v", got, tt.err)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestWriteExitError(t *testing.T) {
	diskFull := errors.New("disk full")
	if got := WriteExitError(1, nil); got != nil {
		t.Errorf("WriteExitError(1, nil) = %v, want nil", got)
	}
	if exitErr, ok := errors.AsType[*coreutils.ExitError](WriteExitError(2, diskFull)); !ok || exitErr.Code != 2 || !errors.Is(exitErr, diskFull) {
		t.Errorf("WriteExitError(2, diskFull) = %v, want code 2 wrapping diskFull", exitErr)
	}
	if exitErr, ok := errors.AsType[*coreutils.ExitError](WriteExitError(1, io.ErrClosedPipe)); !ok || exitErr.Code != 141 || !errors.Is(exitErr, io.ErrClosedPipe) {
		t.Errorf("WriteExitError(1, io.ErrClosedPipe) = %v, want code 141 wrapping io.ErrClosedPipe", exitErr)
	}
}

func TestCheckBrokenPipe(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"--version"}} {
		t.Run(args[0], func(t *testing.T) {
			var stderr bytes.Buffer
			rt := &coreutils.Runtime{Stdout: errWriter{io.ErrClosedPipe}, Stderr: &stderr}
			done, err := Check(rt, "prog", usage, getopt.Set{}, args)
			if !done {
				t.Fatal("Check() = false, want true")
			}
			exitErr, ok := errors.AsType[*coreutils.ExitError](err)
			if !ok || exitErr.Code != 141 {
				t.Errorf("Check() error = %v, want exit code 141", err)
			}
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Errorf("Check() error = %v, want it to wrap io.ErrClosedPipe", err)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}
