//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package tty

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// devDirs holds the directories scanned for the device node behind the
// descriptor, one level deep each.
var devDirs = []string{"/dev", "/dev/pts"}

// fdDirs hold the per-process directories linking descriptors to their
// files, where such links are readable.
var fdDirs = []string{"/proc/self/fd", "/dev/fd"}

// resolve reports whether the standard input is a terminal, with its name
// when it's asked for and can be recovered. The name is only looked up if
// needed: the silent answer is a status alone, touching no host path. An
// input that is a terminal but exposes no file, as a runtime hook can
// fake, is one with no name.
func (p *Prog) resolve(needName bool) (bool, string) {
	if !p.Terminal(0) {
		return false, ""
	}
	if !needName {
		return true, ""
	}
	f, ok := p.Stdin.(*os.File)
	if !ok {
		return true, ""
	}
	name, _ := ttyName(f)
	return true, name
}

// ttyName is the ttyname the standard library doesn't expose: the file
// must be a character device, and its path is the link the system keeps
// for the descriptor, the /dev entry carrying its device number, or the
// name the file was opened with. The link and the label are kept only
// while their path still leads to the descriptor's own node, so a device
// removed or replaced under an open descriptor ends at status 4 rather
// than at a misleading path; the scan of /dev matches on the device
// number alone, as ttyname itself does.
func ttyName(f *os.File) (string, bool) {
	fi, err := f.Stat()
	if err != nil {
		return "", false
	}
	sys, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || fi.Mode()&os.ModeCharDevice == 0 || sys.Rdev == 0 {
		return "", false
	}
	fd := strconv.Itoa(int(f.Fd()))
	for _, dir := range fdDirs {
		link, err := os.Readlink(filepath.Join(dir, fd))
		if err != nil || !filepath.IsAbs(link) {
			continue
		}
		if name, ok := namedNode(link, sys); ok {
			return name, true
		}
	}
	if name := scanDev(devDirs, int64(sys.Rdev)); name != "" {
		return name, true
	}
	return openedName(f, sys)
}

// namedNode returns the path when it still leads to the character device
// that the descriptor's stat data describes, matching its device and inode
// like the same node, so a stale link target, a deleted node carrying the
// kernel's deleted marker, or a replaced file can't be reported.
func namedNode(path string, want *syscall.Stat_t) (string, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	if st.Mode()&os.ModeCharDevice == 0 {
		return "", false
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || sys.Dev != want.Dev || sys.Ino != want.Ino {
		return "", false
	}
	return path, true
}

// scanDev returns the pathname of the character device carrying the given
// number under one of the directories, preferring the names that look
// like terminals. Symbolic links are skipped, so the result is the node
// itself, as ttyname's is, not one of the aliases pointing at it.
func scanDev(dirs []string, want int64) string {
	var found []string
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			st, err := os.Lstat(path)
			if err != nil {
				continue
			}
			mode := st.Mode()
			if mode&os.ModeSymlink != 0 || mode&os.ModeCharDevice == 0 {
				continue
			}
			sys, ok := st.Sys().(*syscall.Stat_t)
			if ok && int64(sys.Rdev) == want {
				found = append(found, path)
			}
		}
	}
	return chooseTTYName(found)
}

// openedName returns the name the file was opened with when it's a /dev
// path that still leads to the descriptor's node, so a stale or
// misleading label can't answer with a false pathname.
func openedName(f *os.File, want *syscall.Stat_t) (string, bool) {
	name := f.Name()
	if !strings.HasPrefix(name, "/dev/") {
		return "", false
	}
	return namedNode(name, want)
}
