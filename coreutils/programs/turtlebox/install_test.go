package turtlebox

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"charm.land/turtle/fsx"
)

func TestInstallLink(t *testing.T) {
	t.Run("symbolic link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links need privileges")
		}
		fsys, _ := testFS(t)

		if err := installLink(fsys, "turtlebox", "cat", false, modeSymlink); err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		info, err := fs.Lstat(fsys, "cat")
		if err != nil {
			t.Fatalf("Lstat() error = %v", err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			t.Error("cat is not a symbolic link")
		}
		if target, err := fs.ReadLink(fsys, "cat"); err != nil || target != "turtlebox" {
			t.Errorf("ReadLink() = %q, %v, want %q, nil", target, err, "turtlebox")
		}
	})

	t.Run("hard link", func(t *testing.T) {
		fsys, _ := testFS(t)

		if err := installLink(fsys, "turtlebox", "cat", false, modeHard); err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		if !sameFile(t, fsys, "cat", "turtlebox") {
			t.Error("cat is not a hard link to turtlebox")
		}
	})

	t.Run("copy", func(t *testing.T) {
		fsys, _ := testFS(t)

		if err := installLink(fsys, "turtlebox", "cat", false, modeCopy); err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		if sameFile(t, fsys, "cat", "turtlebox") {
			t.Error("cat is a link to turtlebox, want a copy")
		}
		info, err := fs.Stat(fsys, "cat")
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
			t.Errorf("cat mode = %v, want it executable", info.Mode())
		}
	})

	t.Run("keeps existing by default", func(t *testing.T) {
		fsys, dir := testFS(t)
		writeFile(t, dir, "cat", "other")

		if err := installLink(fsys, "turtlebox", "cat", false, modeHard); err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		if got := readFile(t, fsys, "cat"); got != "other" {
			t.Errorf("cat = %q, want it left as it was", got)
		}
	})

	t.Run("replaces existing with force", func(t *testing.T) {
		fsys, dir := testFS(t)
		writeFile(t, dir, "cat", "other")

		if err := installLink(fsys, "turtlebox", "cat", true, modeHard); err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		if !sameFile(t, fsys, "cat", "turtlebox") {
			t.Error("cat is not a hard link to turtlebox")
		}
	})

	t.Run("falls back to hard links", func(t *testing.T) {
		fsys, _ := testFS(t)
		refusing := noSymlinks{fsys}

		if err := installLink(refusing, "turtlebox", "cat", false, modeSymlink, modeHard); err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		if !sameFile(t, fsys, "cat", "turtlebox") {
			t.Error("cat is not a hard link to turtlebox")
		}
	})

	t.Run("falls back to a copy", func(t *testing.T) {
		fsys, _ := testFS(t)
		refusing := noLinks{fsys}

		err := installLink(refusing, "turtlebox", "cat", false, modeSymlink, modeHard, modeCopy)
		if err != nil {
			t.Fatalf("installLink() error = %v, want nil", err)
		}
		if got := readFile(t, fsys, "cat"); got != "binary" {
			t.Errorf("cat = %q, want a copy of the executable", got)
		}
	})
}

func TestUninstallLinks(t *testing.T) {
	t.Run("removes symbolic links", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links need privileges")
		}
		fsys, _ := testFS(t)
		names := []string{"cat", "echo"}
		if err := installLinks(fsys, names, "turtlebox", ".", []linkMode{modeSymlink}, false); err != nil {
			t.Fatalf("installLinks() error = %v", err)
		}
		var out bytes.Buffer

		if err := uninstallLinks(fsys, names, "turtlebox", ".", false, &out); err != nil {
			t.Fatalf("uninstallLinks() error = %v, want nil", err)
		}
		for _, name := range names {
			if _, err := fs.Lstat(fsys, name); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s still exists, want it removed", name)
			}
		}
		if out.Len() != 0 {
			t.Errorf("output = %q, want it empty", out.String())
		}
	})

	t.Run("removes hard links", func(t *testing.T) {
		fsys, _ := testFS(t)
		names := []string{"cat"}
		if err := installLinks(fsys, names, "turtlebox", ".", []linkMode{modeHard}, false); err != nil {
			t.Fatalf("installLinks() error = %v", err)
		}

		if err := uninstallLinks(fsys, names, "turtlebox", ".", false, io.Discard); err != nil {
			t.Fatalf("uninstallLinks() error = %v, want nil", err)
		}
		if _, err := fs.Lstat(fsys, "cat"); !errors.Is(err, fs.ErrNotExist) {
			t.Error("cat still exists, want it removed")
		}
	})

	t.Run("keeps links to other programs", func(t *testing.T) {
		fsys, _ := testFS(t)
		if err := fsys.Symlink("other", "cat"); err != nil {
			t.Skipf("symbolic links unavailable: %v", err)
		}

		if err := uninstallLinks(fsys, []string{"cat"}, "turtlebox", ".", false, io.Discard); err != nil {
			t.Fatalf("uninstallLinks() error = %v, want nil", err)
		}
		if _, err := fs.Lstat(fsys, "cat"); err != nil {
			t.Errorf("cat is gone, want it left alone: %v", err)
		}
	})

	t.Run("dry run", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symbolic links need privileges")
		}
		fsys, _ := testFS(t)
		names := []string{"cat"}
		if err := installLinks(fsys, names, "turtlebox", ".", []linkMode{modeSymlink}, false); err != nil {
			t.Fatalf("installLinks() error = %v", err)
		}
		var out bytes.Buffer

		if err := uninstallLinks(fsys, names, "turtlebox", ".", true, &out); err != nil {
			t.Fatalf("uninstallLinks() error = %v, want nil", err)
		}
		if got, want := out.String(), "cat\n"; got != want {
			t.Errorf("output = %q, want %q", got, want)
		}
		if _, err := fs.Lstat(fsys, "cat"); err != nil {
			t.Errorf("cat is gone, want it left alone: %v", err)
		}
	})

	t.Run("missing links", func(t *testing.T) {
		fsys, _ := testFS(t)

		if err := uninstallLinks(fsys, []string{"cat"}, "turtlebox", ".", false, io.Discard); err != nil {
			t.Errorf("uninstallLinks() error = %v, want nil", err)
		}
	})
}

// testFS returns a file system rooted at a temporary directory which holds a
// fake executable named turtlebox, along with the directory path.
func testFS(t *testing.T) (fsys fsx.FS, dir string) {
	t.Helper()
	dir = t.TempDir()
	writeFile(t, dir, "turtlebox", "binary")
	return fsx.SystemFS(dir), dir
}

// writeFile writes a file named name in dir with content.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// readFile returns the contents of the named file of fsys.
func readFile(t *testing.T, fsys fsx.FS, name string) string {
	t.Helper()
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(data)
}

// sameFile reports whether the named files of fsys are the same file.
func sameFile(t *testing.T, fsys fsx.FS, a, b string) bool {
	t.Helper()
	infoA, err := fs.Stat(fsys, a)
	if err != nil {
		t.Fatalf("stat %s: %v", a, err)
	}
	infoB, err := fs.Stat(fsys, b)
	if err != nil {
		t.Fatalf("stat %s: %v", b, err)
	}
	return os.SameFile(infoA, infoB)
}

// noSymlinks is a file system which refuses symbolic links.
type noSymlinks struct {
	fsx.FS
}

func (noSymlinks) Symlink(oldName, newName string) error {
	return &fs.PathError{Op: "symlink", Path: newName, Err: fs.ErrPermission}
}

// noLinks is a file system which refuses symbolic and hard links.
type noLinks struct {
	fsx.FS
}

func (noLinks) Symlink(oldName, newName string) error {
	return &fs.PathError{Op: "symlink", Path: newName, Err: fs.ErrPermission}
}

func (noLinks) Link(oldName, newName string) error {
	return &fs.PathError{Op: "link", Path: newName, Err: fs.ErrPermission}
}
