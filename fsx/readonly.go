package fsx

import (
	"errors"
	"io/fs"
	"os"
	"time"
)

// ErrReadOnly is returned by every write operation of a read-only file system,
// like the EROFS error of a read-only mount.
var ErrReadOnly = errors.New("read-only file system")

// ReadOnlyFS returns a view of fsys that refuses each write operation of the
// FS interface with ErrReadOnly. Reads pass through, and files are opened
// read-only, so writing to them fails as it does on the underlying file
// system. The view doesn't expose SyncFS, since a read-only file system has
// nothing to flush.
func ReadOnlyFS(fsys FS) FS {
	return readOnlyFS{fsys}
}

type readOnlyFS struct {
	FS
}

// writeFlags are the OpenFile flags that ask for a write.
const writeFlags = os.O_WRONLY | os.O_RDWR | os.O_CREATE | os.O_TRUNC | os.O_APPEND | os.O_EXCL

// OpenFile implements WriteFS. Only opens that read are passed through.
func (f readOnlyFS) OpenFile(name string, flag int, perm fs.FileMode) (File, error) {
	if flag&writeFlags != 0 {
		return nil, f.refuse("open", name)
	}
	return f.FS.OpenFile(name, flag, perm)
}

// Chtimes implements ChtimesFS.
func (f readOnlyFS) Chtimes(name string, atime, mtime time.Time) error {
	return f.refuse("chtimes", name)
}

// Chmod implements ChmodFS.
func (f readOnlyFS) Chmod(name string, mode fs.FileMode) error {
	return f.refuse("chmod", name)
}

// Chown implements ChownFS.
func (f readOnlyFS) Chown(name string, uid, gid int) error {
	return f.refuse("chown", name)
}

// Mkdir implements MkdirFS.
func (f readOnlyFS) Mkdir(name string, perm fs.FileMode) error {
	return f.refuse("mkdir", name)
}

// Remove implements RemoveFS.
func (f readOnlyFS) Remove(name string) error {
	return f.refuse("remove", name)
}

// Rename implements RenameFS.
func (f readOnlyFS) Rename(oldName, newName string) error {
	return f.refuse("rename", oldName)
}

// Link implements LinkFS.
func (f readOnlyFS) Link(oldName, newName string) error {
	return f.refuse("link", oldName)
}

// Symlink implements SymlinkFS.
func (f readOnlyFS) Symlink(oldName, newName string) error {
	return f.refuse("symlink", newName)
}

// Stat implements fs.StatFS.
func (f readOnlyFS) Stat(name string) (fs.FileInfo, error) {
	return fs.Stat(f.FS, name)
}

// ReadDir implements fs.ReadDirFS.
func (f readOnlyFS) ReadDir(name string) ([]fs.DirEntry, error) {
	return fs.ReadDir(f.FS, name)
}

// ReadFile implements fs.ReadFileFS.
func (f readOnlyFS) ReadFile(name string) ([]byte, error) {
	return fs.ReadFile(f.FS, name)
}

// Glob implements fs.GlobFS.
func (f readOnlyFS) Glob(pattern string) ([]string, error) {
	return fs.Glob(f.FS, pattern)
}

// Sub implements fs.SubFS. The returned file system is read-only too.
func (f readOnlyFS) Sub(dir string) (fs.FS, error) {
	sub, err := fs.Sub(f.FS, dir)
	if err != nil {
		return nil, err
	}
	if fsys, ok := sub.(FS); ok {
		return ReadOnlyFS(fsys), nil
	}
	return sub, nil
}

func (f readOnlyFS) refuse(op, name string) error {
	return &fs.PathError{Op: op, Path: name, Err: ErrReadOnly}
}

var (
	_ FS            = readOnlyFS{}
	_ ChownFS       = readOnlyFS{}
	_ fs.StatFS     = readOnlyFS{}
	_ fs.ReadDirFS  = readOnlyFS{}
	_ fs.ReadFileFS = readOnlyFS{}
	_ fs.GlobFS     = readOnlyFS{}
	_ fs.SubFS      = readOnlyFS{}
)
