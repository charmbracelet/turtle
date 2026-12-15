package turtlebox

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/fsx"
)

// linkMode is how an installed applet name refers to the executable.
type linkMode int

const (
	modeSymlink linkMode = iota
	modeHard
	modeCopy
)

// install links every bundled utility into dir, or into the directory which
// holds the executable when dir is empty.
func (p *Prog) install(prog, dir string, symbolic, force bool) error {
	exe, err := os.Executable()
	if err != nil {
		return p.fail(prog, err)
	}
	if dir == "" {
		dir = filepath.Dir(exe)
	}
	// Hard links are the only ones Windows creates without privileges, and
	// copies are the last resort of file systems without links at all.
	modes := []linkMode{modeHard, modeCopy}
	if runtime.GOOS != "windows" {
		modes = []linkMode{modeSymlink, modeHard, modeCopy}
	}
	if symbolic {
		modes = []linkMode{modeSymlink}
	}
	err = installLinks(p.FS, slices.Sorted(maps.Keys(p.news)), exe, dir, modes, force)
	if err != nil {
		return p.fail(prog, err)
	}
	return nil
}

// uninstall removes the links install created in dir, or in the directory
// which holds the executable when dir is empty. Links to other programs are
// left alone, and dryRun only lists the ones it would remove.
func (p *Prog) uninstall(prog, dir string, dryRun bool) error {
	exe, err := os.Executable()
	if err != nil {
		return p.fail(prog, err)
	}
	if dir == "" {
		dir = filepath.Dir(exe)
	}
	err = uninstallLinks(p.FS, slices.Sorted(maps.Keys(p.news)), exe, dir, dryRun, p.Stdout)
	if err != nil {
		return p.fail(prog, err)
	}
	return nil
}

// fail reports the error of installing or uninstalling and returns the status
// to exit with.
func (p *Prog) fail(prog string, err error) error {
	stdopts.Errorf(p.Runtime, prog, "%v", err)
	return &coreutils.ExitError{Code: 1}
}

// installLinks links each of names to exe in dir, trying the modes in order.
func installLinks(fsys fsx.FS, names []string, exe, dir string, modes []linkMode, force bool) error {
	for _, name := range names {
		if err := installLink(fsys, exe, appletPath(dir, name), force, modes...); err != nil {
			return err
		}
	}
	return nil
}

// uninstallLinks removes each of names from dir when it links to exe, listing
// them on out instead when dryRun is set.
func uninstallLinks(fsys fsx.FS, names []string, exe, dir string, dryRun bool, out io.Writer) error {
	for _, name := range names {
		path := appletPath(dir, name)
		ours, err := linksTo(fsys, exe, dir, path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !ours {
			continue
		}
		if dryRun {
			fmt.Fprintln(out, path)
			continue
		}
		if err := fsys.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

// appletPath returns the file system path of the name of one applet in dir.
func appletPath(dir, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.ToSlash(filepath.Join(dir, name))
}

// installLink creates path as a link to exe, replacing it when force is set
// and leaving it as it is otherwise.
func installLink(fsys fsx.FS, exe, path string, force bool, modes ...linkMode) error {
	_, err := fs.Lstat(fsys, path)
	switch {
	case err == nil:
		if !force {
			return nil
		}
		if err := fsys.Remove(path); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	return link(fsys, exe, path, modes...)
}

// link creates path as another name of exe, trying each mode in turn, so a
// file system without symbolic or hard links still gets a copy.
func link(fsys fsx.FS, exe, path string, modes ...linkMode) error {
	var err error
	for _, mode := range modes {
		switch mode {
		case modeSymlink:
			err = fsys.Symlink(exe, path)
		case modeHard:
			err = fsys.Link(exe, path)
		case modeCopy:
			err = copyExecutable(fsys, exe, path)
		}
		if err == nil {
			return nil
		}
		// A copy which failed halfway leaves the path behind.
		_ = fsys.Remove(path)
	}
	return err
}

// copyExecutable writes a copy of exe at path, with the permissions it needs
// to run.
func copyExecutable(fsys fsx.FS, exe, path string) error {
	src, err := fsys.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := fsys.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}

// linksTo reports whether path is one of the links install creates to exe,
// resolving the relative targets of symbolic links against dir.
func linksTo(fsys fsx.FS, exe, dir, path string) (bool, error) {
	info, err := fs.Lstat(fsys, path)
	if err != nil {
		return false, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		target, err := fs.ReadLink(fsys, path)
		if err != nil {
			return false, err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(dir, target)
		}
		return equalPath(target, exe), nil
	}
	exeInfo, err := fs.Stat(fsys, exe)
	if err != nil {
		return false, err
	}
	return os.SameFile(info, exeInfo), nil
}

// equalPath reports whether two file paths name the same entry, ignoring case
// on Windows.
func equalPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
