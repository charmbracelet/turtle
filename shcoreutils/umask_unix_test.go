//go:build unix

package shcoreutils

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"mvdan.cc/sh/v3/interp"
	"mvdan.cc/sh/v3/syntax"
)

// The umask builtin only applies to redirections, like for external
// programs, so utilities create files with the process umask. Not parallel,
// as reading the process umask briefly changes it.
func TestExecHandlerUmask(t *testing.T) {
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	want := fs.FileMode(0o666 &^ mask)

	dir := t.TempDir()
	out, err := runScript(t, dir, "umask 077; touch f; umask 000; touch g")
	if err != nil {
		t.Fatalf("unexpected error: %v (output %q)", err, out)
	}
	for _, name := range []string{"f", "g"} {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", name, got, want)
		}
	}
}

// On Linux the process umask is read on every call, so a change between two
// calls in one script is seen.
func TestExecHandlerProcessUmaskChange(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the process umask is only read on each call on Linux")
	}
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)

	dir := t.TempDir()
	var out strings.Builder
	r, err := interp.New(
		interp.Dir(dir),
		interp.StdIO(nil, &out, &out),
		interp.ExecHandlers(New(), func(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
			return func(ctx context.Context, args []string) error {
				if args[0] == "setumask" {
					syscall.Umask(0o077)
					return nil
				}
				return next(ctx, args)
			}
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	program, err := syntax.NewParser().Parse(strings.NewReader("touch f; setumask; touch g"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(t.Context(), program); err != nil {
		t.Fatalf("unexpected error: %v (output %q)", err, out.String())
	}
	for _, test := range []struct {
		name string
		want fs.FileMode
	}{
		{"f", 0o644},
		{"g", 0o600},
	} {
		fi, err := os.Stat(filepath.Join(dir, test.name))
		if err != nil {
			t.Fatal(err)
		}
		if got := fi.Mode().Perm(); got != test.want {
			t.Errorf("%s mode = %04o, want %04o", test.name, got, test.want)
		}
	}
}
