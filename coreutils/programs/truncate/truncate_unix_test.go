//go:build unix

package truncate

import (
	"bytes"
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/fsx"
)

func TestRunFIFO(t *testing.T) {
	t.Run("a FIFO without a reader fails instead of blocking", func(t *testing.T) {
		dir := t.TempDir()
		if err := syscall.Mkfifo(filepath.Join(dir, "ff"), 0o644); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
		stderr := new(bytes.Buffer)
		rt := &coreutils.Runtime{Stdout: new(bytes.Buffer), Stderr: stderr, FS: fsx.SystemFS(dir)}
		done := make(chan error, 1)
		go func() { done <- New(rt).Run(t.Context(), "-s", "0", "ff") }()
		var err error
		select {
		case err = <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Run() blocked opening the FIFO")
		}
		if exit, ok := errors.AsType[*coreutils.ExitError](err); !ok || exit.Code != 1 {
			t.Fatalf("Run() error = %v, want exit 1", err)
		}
		if want := "truncate: cannot open ff for writing: " + syscall.ENXIO.Error() + "\n"; stderr.String() != want {
			t.Errorf("stderr = %q, want %q", stderr.String(), want)
		}
	})
}
