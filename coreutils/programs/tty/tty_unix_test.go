//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package tty

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"charm.land/turtle/coreutils"
)

// devZero names a second character device, so a label can be proven wrong
// against the node the descriptor refers to.
const devZero = "/dev/zero"

// statOf returns the system stat data of an open file.
func statOf(t *testing.T, f *os.File) *syscall.Stat_t {
	t.Helper()

	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no Stat_t for %s", f.Name())
	}
	return sys
}

func TestTTYName(t *testing.T) {
	tests := []struct {
		name   string
		open   func(*testing.T) *os.File
		want   string
		wantOK bool
	}{
		{
			name: "a character device is named from /dev",
			open: func(t *testing.T) *os.File {
				f, err := os.Open(os.DevNull)
				if err != nil {
					t.Fatal(err)
				}
				return f
			},
			want:   os.DevNull,
			wantOK: true,
		},
		{
			name: "a regular file has no name",
			open: func(t *testing.T) *os.File {
				f, err := os.Create(filepath.Join(t.TempDir(), "f"))
				if err != nil {
					t.Fatal(err)
				}
				return f
			},
		},
		{
			name: "a pipe has no name",
			open: func(t *testing.T) *os.File {
				r, w, err := os.Pipe()
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { w.Close() })
				return r
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := test.open(t)
			t.Cleanup(func() { f.Close() })

			got, ok := ttyName(f)
			if ok != test.wantOK {
				t.Fatalf("ttyName() ok = %v, want %v (name %q)", ok, test.wantOK, got)
			}
			if test.wantOK && got != test.want {
				t.Errorf("ttyName() = %q, want %q", got, test.want)
			}
		})
	}
}

// TestTTYNameMisleadingLabel opens one device under the pathname of
// another: the resolved name must be the node's, not the label's.
func TestTTYNameMisleadingLabel(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { null.Close() })
	liar := os.NewFile(null.Fd(), devZero)

	got, ok := ttyName(liar)
	if !ok {
		t.Fatalf("ttyName() ok = false, want the node name of %s", os.DevNull)
	}
	if got != os.DevNull {
		t.Errorf("ttyName() = %q, want %q", got, os.DevNull)
	}
}

func TestNamedNode(t *testing.T) {
	null := openDevNull(t)
	sys := statOf(t, null)

	dir := t.TempDir()
	replaced := filepath.Join(dir, "tty0")
	if err := os.WriteFile(replaced, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "unmade"), dangling); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path string
		want string
		ok   bool
	}{
		{
			name: "the live node is kept",
			path: os.DevNull,
			want: os.DevNull,
			ok:   true,
		},
		{
			// The shape of the link a descriptor keeps once the
			// device node is removed underneath it.
			name: "a deleted marker is refused",
			path: os.DevNull + " (deleted)",
		},
		{
			name: "a path replaced by a regular file is refused",
			path: replaced,
		},
		{
			name: "a dangling alias is refused",
			path: dangling,
		},
		{
			name: "the label of another node is refused",
			path: devZero,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := namedNode(test.path, sys)
			if got != test.want || ok != test.ok {
				t.Errorf("namedNode(%q) = (%q, %v), want (%q, %v)", test.path, got, ok, test.want, test.ok)
			}
		})
	}
}

func TestOpenedName(t *testing.T) {
	null := openDevNull(t)
	zero, err := os.Open(devZero)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { zero.Close() })
	sys := statOf(t, null)

	tests := []struct {
		name string
		f    *os.File
		want string
		ok   bool
	}{
		{
			name: "an honest label is kept",
			f:    null,
			want: os.DevNull,
			ok:   true,
		},
		{
			name: "the label of another node is refused",
			f:    os.NewFile(null.Fd(), devZero),
		},
		{
			name: "a path outside /dev is refused",
			f:    os.NewFile(null.Fd(), "not-dev-null"),
		},
		{
			name: "a stale /dev label is refused",
			f:    os.NewFile(null.Fd(), "/dev/no-such-node-42"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := openedName(test.f, sys)
			if got != test.want || ok != test.ok {
				t.Errorf("openedName() = (%q, %v), want (%q, %v)", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestScanDev(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { null.Close() })
	want := int64(statOf(t, null).Rdev)

	aliasDir := t.TempDir()
	if err := os.Symlink(os.DevNull, filepath.Join(aliasDir, "ttys999")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(aliasDir, "ttys1000"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("symlink aliases and non-devices are skipped", func(t *testing.T) {
		if got := scanDev([]string{aliasDir}, want); got != "" {
			t.Errorf("scanDev() = %q, want no match: %s aliases the device but is not the node", got, filepath.Join(aliasDir, "ttys999"))
		}
	})

	t.Run("the real node wins over an alias directory", func(t *testing.T) {
		got := scanDev([]string{aliasDir, "/dev", "/dev/pts"}, want)
		if got != os.DevNull {
			t.Errorf("scanDev() = %q, want %q", got, os.DevNull)
		}
	})

	t.Run("duplicate candidates resolve once", func(t *testing.T) {
		got := scanDev([]string{"/dev", "/dev", "/dev/pts"}, want)
		if got != os.DevNull {
			t.Errorf("scanDev() = %q, want %q", got, os.DevNull)
		}
	})
}

// TestRealTerminal checks the resolution against the controlling
// terminal, when the test process has one: the reported pathname must be
// a single line under /dev/ that leads to the very node the descriptor
// refers to, the accuracy promise of ttyname.
func TestRealTerminal(t *testing.T) {
	f, err := os.Open("/dev/tty")
	if err != nil {
		t.Skipf("no controlling terminal: %v", err)
	}
	t.Cleanup(func() { f.Close() })

	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	rt := &coreutils.Runtime{Stdin: f, Stdout: stdout, Stderr: stderr}
	if err := New(rt).Run(t.Context()); err != nil {
		t.Fatalf("Run() error = %v, want nil (exit status 0)", err)
	}
	if stderr.String() != "" {
		t.Errorf("Run() stderr = %q, want empty", stderr.String())
	}
	got := stdout.String()
	name, found := strings.CutSuffix(got, "\n")
	if !found || !strings.HasPrefix(name, "/dev/") || strings.Contains(name, "\n") {
		t.Fatalf("Run() stdout = %q, want a single /dev/ pathname", got)
	}

	want := statOf(t, f)
	info, err := os.Lstat(name)
	if err != nil {
		t.Fatalf("Lstat(%q): %v", name, err)
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("no Stat_t for %q", name)
	}
	if info.Mode()&os.ModeCharDevice == 0 || sys.Dev != want.Dev || sys.Ino != want.Ino {
		t.Errorf("Run() reported %q (dev %d ino %d), want the descriptor's node (dev %d ino %d)",
			name, sys.Dev, sys.Ino, want.Dev, want.Ino)
	}
}
