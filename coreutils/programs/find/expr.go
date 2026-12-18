package find

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"charm.land/turtle/coreutils/internal/fileinfo"
	"charm.land/turtle/coreutils/internal/filemode"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/fsx"
)

// file is one file of the traversal.
type file struct {
	Name   string // the pathname as the traversal builds it
	FSName string // the pathname the file system is asked for
	Depth  int    // the number of levels below the starting point
	root   string // the starting point as given
	typ    fs.FileMode
	fi     fs.FileInfo // nil when the expression reads no information
}

// Type returns the type bits of the file, per the follow rules.
func (f file) Type() fs.FileMode { return f.typ }

// relName returns the pathname with the starting point it was found below
// removed from the beginning, which %P writes.
func (f file) relName() string {
	switch {
	case f.Name == f.root:
		return ""
	case f.root == "/":
		return f.Name[1:]
	case len(f.Name) > len(f.root)+1 && f.Name[:len(f.root)] == f.root && f.Name[len(f.root)] == '/':
		return f.Name[len(f.root)+1:]
	}
	return f.Name
}

// expr is one node of the expression tree evaluated on every file.
type expr interface {
	eval(s *state, f file) bool

	// needsInfo reports whether evaluating the node reads the information
	// of the files, beyond their names and types.
	needsInfo() bool
}

// andExpr is the conjunction of two expressions, the second one skipped
// when the first is false.
type andExpr struct {
	left, right expr
}

func (e andExpr) needsInfo() bool { return e.left.needsInfo() || e.right.needsInfo() }

func (e andExpr) eval(s *state, f file) bool {
	if s.brokenPipe || !e.left.eval(s, f) || s.brokenPipe {
		return false
	}
	return e.right.eval(s, f)
}

// orExpr is the alternation of two expressions, the second one skipped when
// the first is true.
type orExpr struct {
	left, right expr
}

func (e orExpr) needsInfo() bool { return e.left.needsInfo() || e.right.needsInfo() }

func (e orExpr) eval(s *state, f file) bool {
	if s.brokenPipe {
		return false
	}
	if e.left.eval(s, f) {
		return true
	}
	if s.brokenPipe {
		return false
	}
	return e.right.eval(s, f)
}

// notExpr negates an expression.
type notExpr struct {
	inner expr
}

func (e notExpr) needsInfo() bool { return e.inner.needsInfo() }

func (e notExpr) eval(s *state, f file) bool {
	if s.brokenPipe {
		return false
	}
	return !e.inner.eval(s, f)
}

// listExpr is the comma operator: both sides are always evaluated, and the
// value of the second one is the result.
type listExpr struct {
	left, right expr
}

func (e listExpr) needsInfo() bool { return e.left.needsInfo() || e.right.needsInfo() }

func (e listExpr) eval(s *state, f file) bool {
	if s.brokenPipe {
		return false
	}
	e.left.eval(s, f)
	if s.brokenPipe {
		return false
	}
	return e.right.eval(s, f)
}

// trueExpr is -true.
type trueExpr struct{}

func (trueExpr) needsInfo() bool { return false }

func (e trueExpr) eval(s *state, f file) bool { return true }

// falseExpr is -false.
type falseExpr struct{}

func (falseExpr) needsInfo() bool { return false }

func (e falseExpr) eval(s *state, f file) bool { return false }

// nameExpr is the -name and -iname primary: the basename matches a pattern.
type nameExpr struct {
	re *regexp.Regexp
}

func (nameExpr) needsInfo() bool { return false }

func (e nameExpr) eval(s *state, f file) bool {
	return e.re.MatchString(basename(f.Name))
}

// pathMatch is the -path, -wholename and their case-insensitive forms: the
// whole pathname matches a pattern.
type pathMatch struct {
	re *regexp.Regexp
}

func (pathMatch) needsInfo() bool { return false }

func (e pathMatch) eval(s *state, f file) bool {
	return e.re.MatchString(f.Name)
}

// linkMatch is the -lname and -ilname primary: the target of a symbolic
// link matches a pattern.
type linkMatch struct {
	re *regexp.Regexp
}

func (linkMatch) needsInfo() bool { return false }

func (e linkMatch) eval(s *state, f file) bool {
	if f.Type()&fs.ModeSymlink == 0 {
		return false
	}
	if s.opts.follow == 'L' {
		// Every followed link but a broken one isn't seen as one.
		return false
	}
	return e.re.MatchString(s.linkTarget(f))
}

// regexMatch is the -regex and -iregex primary: the whole pathname matches
// a regular expression.
type regexMatch struct {
	re *regexp.Regexp
}

func (regexMatch) needsInfo() bool { return false }

func (e regexMatch) eval(s *state, f file) bool {
	return e.re.MatchString(f.Name)
}

// typeExpr is the -type primary, which may hold a list of types.
type typeExpr struct {
	typs []fs.FileMode
}

func (typeExpr) needsInfo() bool { return false }

func (e typeExpr) eval(s *state, f file) bool {
	return matchType(e.typs, f.Type())
}

// matchType reports whether the type of a file is one of the wanted ones.
func matchType(typs []fs.FileMode, typ fs.FileMode) bool {
	return slices.Contains(typs, typ)
}

// xtypeExpr is the -xtype primary: like -type, but checking the type a
// symbolic link points to instead of the link's own.
type xtypeExpr struct {
	typs []fs.FileMode
}

func (xtypeExpr) needsInfo() bool { return false }

func (e xtypeExpr) eval(s *state, f file) bool {
	if f.Type()&fs.ModeSymlink == 0 {
		return matchType(e.typs, f.Type())
	}
	// Under -L only the broken links are seen as ones, and under -H the
	// starting points are followed as -L would.
	followed := s.opts.follow == 'L' || f.Depth == 0 && s.opts.follow == 'H'
	if followed {
		return matchType(e.typs, fs.ModeSymlink)
	}
	// Check the type of the target, which a broken or looping link never
	// reaches: it counts as of type l.
	tfi, err := fs.Stat(s.p.FS, f.FSName)
	if err != nil {
		return matchType(e.typs, fs.ModeSymlink)
	}
	return matchType(e.typs, tfi.Mode().Type())
}

// permExpr is the -perm primary. With all set, at least the bits of the
// template must match; with any set, at least one of them must.
type permExpr struct {
	spec filemode.Spec
	all  bool
	any  bool
}

func (permExpr) needsInfo() bool { return true }

func (e permExpr) eval(s *state, f file) bool {
	want := e.spec(0, f.fi.IsDir(), 0) & filemode.AccessBits
	have := f.fi.Mode() & filemode.AccessBits
	switch {
	case e.all:
		return have&want == want
	case e.any:
		// A template with no bits set matches every file.
		return want == 0 || have&want != 0
	default:
		return have == want
	}
}

// linksExpr is the -links primary.
type linksExpr struct {
	n num
}

func (linksExpr) needsInfo() bool { return true }

func (e linksExpr) eval(s *state, f file) bool {
	nlink := int64(1)
	if st, ok := fileinfo.Stat(f.fi); ok && st.Nlink != 0 {
		nlink = int64(st.Nlink)
	}
	return e.n.match(nlink)
}

// userExpr is the -user primary.
type userExpr struct {
	uid int
}

func (userExpr) needsInfo() bool { return true }

func (e userExpr) eval(s *state, f file) bool {
	uid, _, ok := fsx.Owner(f.fi)
	return ok && uid == e.uid
}

// groupExpr is the -group primary.
type groupExpr struct {
	gid int
}

func (groupExpr) needsInfo() bool { return true }

func (e groupExpr) eval(s *state, f file) bool {
	_, gid, ok := fsx.Owner(f.fi)
	return ok && gid == e.gid
}

// uidExpr is the -uid primary.
type uidExpr struct {
	n num
}

func (uidExpr) needsInfo() bool { return true }

func (e uidExpr) eval(s *state, f file) bool {
	uid, _, ok := fsx.Owner(f.fi)
	if !ok {
		return false
	}
	return e.n.match(int64(uid))
}

// gidExpr is the -gid primary.
type gidExpr struct {
	n num
}

func (gidExpr) needsInfo() bool { return true }

func (e gidExpr) eval(s *state, f file) bool {
	_, gid, ok := fsx.Owner(f.fi)
	if !ok {
		return false
	}
	return e.n.match(int64(gid))
}

// nouserExpr is the -nouser primary.
type nouserExpr struct{}

func (nouserExpr) needsInfo() bool { return true }

func (e nouserExpr) eval(s *state, f file) bool {
	uid, _, ok := fsx.Owner(f.fi)
	if !ok {
		return false
	}
	_, err := user.LookupId(strconv.Itoa(uid))
	return err != nil
}

// nogroupExpr is the -nogroup primary.
type nogroupExpr struct{}

func (nogroupExpr) needsInfo() bool { return true }

func (e nogroupExpr) eval(s *state, f file) bool {
	_, gid, ok := fsx.Owner(f.fi)
	if !ok {
		return false
	}
	_, err := user.LookupGroupId(strconv.Itoa(gid))
	return err != nil
}

// inumExpr is the -inum primary.
type inumExpr struct {
	n num
}

func (inumExpr) needsInfo() bool { return true }

func (e inumExpr) eval(s *state, f file) bool {
	st, ok := fileinfo.Stat(f.fi)
	if !ok {
		return e.n.match(0)
	}
	return e.n.match(int64(st.Ino))
}

// samefileExpr is the -samefile primary.
type samefileExpr struct {
	dev uint64
	ino uint64
}

func (samefileExpr) needsInfo() bool { return true }

func (e samefileExpr) eval(s *state, f file) bool {
	st, ok := fileinfo.Stat(f.fi)
	return ok && st.Dev == e.dev && st.Ino == e.ino
}

// sizeExpr is the -size primary.
type sizeExpr struct {
	n    num
	unit int64
}

func (sizeExpr) needsInfo() bool { return true }

func (e sizeExpr) eval(s *state, f file) bool {
	size := f.fi.Size()
	units := (size + e.unit - 1) / e.unit
	return e.n.match(units)
}

// emptyExpr is the -empty primary.
type emptyExpr struct{}

func (emptyExpr) needsInfo() bool { return true }

func (e emptyExpr) eval(s *state, f file) bool {
	if f.fi.IsDir() {
		entries, err := fs.ReadDir(s.p.FS, f.FSName)
		return err == nil && len(entries) == 0
	}
	return f.fi.Mode().IsRegular() && f.fi.Size() == 0
}

// fileTime returns the time of a file a time selector checks, falling
// back to the modification time, which a file system always reports.
func fileTime(fi fs.FileInfo, which byte) time.Time {
	switch which {
	case 'a':
		if t, ok := fsx.Atime(fi); ok {
			return t
		}
	case 'c':
		if t, ok := fileinfo.Ctime(fi); ok {
			return t
		}
	}
	return fi.ModTime()
}

// timeMatch checks a file time against the boundary of a time primary.
type timeMatch struct {
	reftime time.Time
	window  time.Duration
	op      byte // '>', '<' or '=' for the window ending at reftime+window
}

func (m timeMatch) match(t time.Time) bool {
	switch m.op {
	case '>':
		return t.After(m.reftime)
	case '<':
		return t.Before(m.reftime)
	default:
		return t.After(m.reftime) && !t.After(m.reftime.Add(m.window))
	}
}

// timeExpr is the -atime, -ctime, -mtime, -amin, -cmin and -mmin primary.
type timeExpr struct {
	which byte // 'a', 'c' or 'm'
	when  timeMatch
}

func (timeExpr) needsInfo() bool { return true }

func (e timeExpr) eval(s *state, f file) bool {
	return e.when.match(s.timeOf(f.fi, e.which))
}

// newerExpr is the -newer, -anewer, -cnewer and -newerXY primaries.
type newerExpr struct {
	which byte      // the time of the file checked: 'a', 'c' or 'm'
	ref   time.Time // the reference time
	never bool      // the reference has no time, so the test always fails
}

func (newerExpr) needsInfo() bool { return true }

func (e newerExpr) eval(s *state, f file) bool {
	if e.never {
		return false
	}
	return s.timeOf(f.fi, e.which).After(e.ref)
}

// usedExpr is the -used primary.
type usedExpr struct {
	when timeMatch
}

func (usedExpr) needsInfo() bool { return true }

func (e usedExpr) eval(s *state, f file) bool {
	atime := s.timeOf(f.fi, 'a')
	ctime := s.timeOf(f.fi, 'c')
	if atime.Before(ctime) {
		return false
	}
	return e.when.match(time.Unix(0, 0).Add(ctime.Sub(atime)))
}

// accessExpr is the -readable, -writable and -executable primary, which is
// approximated from the permission bits, as no access control list can be
// consulted.
type accessExpr struct {
	bit fs.FileMode // 0o400 to read, 0o200 to write, 0o100 to execute
}

func (accessExpr) needsInfo() bool { return true }

func (e accessExpr) eval(s *state, f file) bool {
	uid, gid, ok := fsx.Owner(f.fi)
	if !ok {
		return false
	}
	m := f.fi.Mode()
	if uid == currentUser {
		if currentUser == 0 {
			// The superuser reads and writes everything, and executes
			// whatever anyone can.
			if e.bit == 0o400 || e.bit == 0o200 {
				return true
			}
			return m&0o111 != 0
		}
		return m&e.bit != 0
	}
	if gid == currentGroup {
		return m&(e.bit>>3) != 0
	}
	return m&(e.bit>>6) != 0
}

// currentUser and currentGroup are the identifiers the access primaries
// approximate the checks of.
var (
	currentUser  = os.Getuid()
	currentGroup = os.Getgid()
)

// printExpr is the -print, -print0 and -fprint family primary.
type printExpr struct {
	zero bool
	file string // the file to write to, or the standard output
}

func (printExpr) needsInfo() bool { return false }

func (e printExpr) eval(s *state, f file) bool {
	ending := "\n"
	if e.zero {
		ending = "\x00"
	}
	if _, err := io.WriteString(s.out(e.file), f.Name+ending); err != nil {
		s.writeError(err)
	}
	return true
}

// lsExpr is the -ls and -fls primary.
type lsExpr struct {
	file string // the file to write to, or the standard output
}

func (lsExpr) needsInfo() bool { return true }

func (e lsExpr) eval(s *state, f file) bool {
	if err := listFile(s, s.out(e.file), f); err != nil {
		s.writeError(err)
	}
	return true
}

// printfExpr is the -printf and -fprintf primary.
type printfExpr struct {
	format printfFormat
	file   string // the file to write to, or the standard output
}

func (e printfExpr) needsInfo() bool { return e.format.needsInfo() }

func (e printfExpr) eval(s *state, f file) bool {
	if err := e.format.write(s, s.out(e.file), f); err != nil {
		s.writeError(err)
	}
	return true
}

// pruneExpr is the -prune primary.
type pruneExpr struct{}

func (pruneExpr) needsInfo() bool { return false }

func (e pruneExpr) eval(s *state, f file) bool {
	s.pruned = true
	return true
}

// quitExpr is the -quit primary.
type quitExpr struct{}

func (quitExpr) needsInfo() bool { return false }

func (e quitExpr) eval(s *state, f file) bool {
	s.quit = true
	return true
}

// depthExpr is the -depth primary, always true, which the traversal reads
// from the options instead.
type depthExpr struct{}

func (depthExpr) needsInfo() bool { return false }

func (e depthExpr) eval(s *state, f file) bool { return true }

// mountExpr is the -mount primary, always true, which the traversal reads
// from the options instead.
type mountExpr struct{}

func (mountExpr) needsInfo() bool { return false }

func (e mountExpr) eval(s *state, f file) bool { return true }

// xdevExpr is the -xdev primary, always true, which the traversal reads
// from the options instead.
type xdevExpr struct{}

func (xdevExpr) needsInfo() bool { return false }

func (e xdevExpr) eval(s *state, f file) bool { return true }

// daystartExpr is the -daystart option, always true, which the time
// primaries read from the options instead.
type daystartExpr struct{}

func (daystartExpr) needsInfo() bool { return false }

func (e daystartExpr) eval(s *state, f file) bool { return true }

// followExpr is the -follow option, always true, which makes the traversal
// follow every symbolic link.
type followExpr struct{}

func (followExpr) needsInfo() bool { return false }

func (e followExpr) eval(s *state, f file) bool { return true }

// ignoreRaceExpr is the -ignore_readdir_race option, always true, which the
// traversal reads from the options instead.
type ignoreRaceExpr struct{}

func (ignoreRaceExpr) needsInfo() bool { return false }

func (e ignoreRaceExpr) eval(s *state, f file) bool { return true }

// noIgnoreRaceExpr is the -noignore_readdir_race option, always true, which
// the traversal reads from the options instead.
type noIgnoreRaceExpr struct{}

func (noIgnoreRaceExpr) needsInfo() bool { return false }

func (e noIgnoreRaceExpr) eval(s *state, f file) bool { return true }

// maxDepthExpr is the -maxdepth option, always true, which the traversal
// reads from the options instead.
type maxDepthExpr struct {
	n int
}

func (maxDepthExpr) needsInfo() bool { return false }

func (e maxDepthExpr) eval(s *state, f file) bool { return true }

// minDepthExpr is the -mindepth option, always true, which the traversal
// reads from the options instead.
type minDepthExpr struct {
	n int
}

func (minDepthExpr) needsInfo() bool { return false }

func (e minDepthExpr) eval(s *state, f file) bool { return true }

// deleteExpr is the -delete action, which removes the file and reports
// whether it succeeded. It acts after the entries of a directory, as it
// implies -depth.
type deleteExpr struct{}

func (deleteExpr) needsInfo() bool { return false }

func (e deleteExpr) eval(s *state, f file) bool {
	if f.Name == "." {
		// GNU find skips the current directory given as a starting point.
		return true
	}
	name := f.FSName
	var err error
	if f.Depth == 0 && endsInDot(f.Name) {
		// The cleaned name would remove the directory itself; the name as
		// given lets the system refuse it, as it does for GNU find. Windows
		// drops such trailing components itself, so it's refused here.
		name = s.p.FsAbs(f.Name)
		if runtime.GOOS == "windows" {
			err = syscall.EINVAL
		}
	}
	if err == nil {
		err = s.p.FS.Remove(name)
	}
	if err == nil {
		return true
	}
	if s.opts.ignoreRace && errors.Is(err, fs.ErrNotExist) {
		return true
	}
	s.stdout.Errorf("cannot delete '%s': %v", f.Name, patherr.Unwrap(err))
	s.failed = true
	return false
}

// endsInDot reports whether the last component of a pathname, ignoring
// trailing slashes, is "." or "..".
func endsInDot(name string) bool {
	trimmed := strings.TrimRight(name, "/")
	if trimmed == "" {
		return false
	}
	base := basename(trimmed)
	return base == "." || base == ".."
}

// execExpr is the -exec, -execdir, -ok and -okdir primary. In the
// aggregating form, the last argument is replaced by the set of pathnames
// it holds.
type execExpr struct {
	ok   bool
	dir  bool // run in the directory of the file
	plus bool
	args []string
	set  []execItem
}

func (*execExpr) needsInfo() bool { return false }

func (e *execExpr) eval(s *state, f file) bool {
	arg, dir := e.target(s, f)
	if e.plus {
		e.set = append(e.set, execItem{arg: arg, dir: dir})
		if e.setSize() > execSetLimit {
			s.flushExec(e)
		}
		return true
	}
	args := make([]string, len(e.args))
	for i, a := range e.args {
		args[i] = strings.ReplaceAll(a, "{}", arg)
	}
	if e.ok && !s.confirm(args) {
		return false
	}
	return s.runExec(dir, args) == 0
}

// target returns what {} stands for: the pathname, or with -execdir the
// name of the file in the directory it runs in, and that directory. The
// directory is the one the pathname as written lies in, so the starting
// point "." runs in the working directory itself, as GNU find does.
func (e *execExpr) target(s *state, f file) (arg, dir string) {
	if !e.dir {
		return f.Name, ""
	}
	trimmed := strings.TrimRight(f.Name, "/")
	if trimmed == "" {
		return "/", "/"
	}
	arg = "./" + path.Base(trimmed)
	if len(trimmed) < len(f.Name) {
		arg += "/"
	}
	return arg, s.p.FsPath(path.Dir(trimmed))
}

// setSize returns the size of the set of pathnames aggregated so far.
func (e *execExpr) setSize() int {
	n := 0
	for _, item := range e.set {
		n += len(item.arg) + 1
	}
	return n
}

// execSetLimit is the size at which a set of aggregated pathnames is
// flushed, keeping the command lines within the usual ARG_MAX limits.
const execSetLimit = 128 * 1024
