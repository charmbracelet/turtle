//go:build unix

package fsx

import (
	"io/fs"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestSystemFSStatFIFO(t *testing.T) {
	dir := t.TempDir()
	fsys := SystemFS(dir)

	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644); err != nil {
		t.Fatalf("Mkfifo() error = %v", err)
	}

	// Opening a FIFO without a writer blocks, so Stat runs in a goroutine to
	// fail the test instead of hanging it.
	type result struct {
		fi  fs.FileInfo
		err error
	}
	done := make(chan result, 1)
	go func() {
		fi, err := fs.Stat(fsys, "fifo")
		done <- result{fi, err}
	}()

	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("Stat() error = %v", r.err)
		}
		if r.fi.Mode()&fs.ModeNamedPipe == 0 {
			t.Errorf("Stat() Mode() = %v, want a named pipe", r.fi.Mode())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stat() of a FIFO blocked")
	}
}
