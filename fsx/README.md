# charm.land/turtle/fsx

[![Go Reference](https://pkg.go.dev/badge/charm.land/turtle/fsx.svg)](https://pkg.go.dev/charm.land/turtle/fsx)

A superset of [`io/fs.FS`][io-fs-fs] that also supports
write-like operations.

The file system interface from the Go standard library is read-only. This
package embeds it and extends it with write-like operations, keeping the read
side fully compatible with the stdlib.

## Installation

```bash
go install charm.land/turtle/fsx@latest
```

## Example

The same file system value supports writes and the standard library's read
helpers. [`SystemFS("")`][fsx-system-fs] resolves relative names in the current
working directory of the process:

```go
package main

import (
    "fmt"
    "io"
    "io/fs"
    "log"
    "os"

    "charm.land/turtle/fsx"
)

func main() {
    const workingDir = "" // empty means current

    fsys := fsx.SystemFS(workingDir)
    flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
    f, err := fsys.OpenFile("hello.txt", flags, 0o644)
    if err != nil {
        log.Fatal(err)
    }
    defer f.Close()

    if _, err := io.WriteString(f, "hello, world\n"); err != nil {
        log.Fatal(err)
    }
    contents, err := fs.ReadFile(fsys, "hello.txt")
    if err != nil {
        log.Fatal(err)
    }
    fmt.Print(string(contents))
}
```

To execute the same operations in memory, replace [`SystemFS`][fsx-system-fs]
with an empty [`fsx.MemoryFS{}`][fsx-memory-fs]. Files can also be seeded when
constructing the map, as shown below.

## Interfaces

### [`fsx.FS`][fsx-fs]

The main interface, [`fsx.FS`][fsx-fs], embeds [`io/fs.FS`][io-fs-fs] plus:

- [`WriteFS`][fsx-write-fs]
- [`ChtimesFS`][fsx-chtimes-fs]
- [`ChmodFS`][fsx-chmod-fs]
- [`MkdirFS`][fsx-mkdir-fs]
- [`RemoveFS`][fsx-remove-fs]
- [`RenameFS`][fsx-rename-fs]
- [`LinkFS`][fsx-link-fs]
- [`SymlinkFS`][fsx-symlink-fs]

### [`fsx.File`][fsx-file]

[`fsx.File`][fsx-file] embeds [`io/fs.FS`][io-fs-fs] + [`io.Writer`][io-writer].

Additionally, we expose additional functionality like:

* [`fsx.Atime`][fsx-atime] reads the last access time of a file, which
  [`fs.FileInfo`][io-fs-file-info] doesn't expose
* [`fsx.Owner`][fsx-owner] reads the numeric owner and group IDs of a file for
  the same reason
* [`fsx.SeekFile`][fsx-seek-file] is a file whose offset can be changed, like
  [`os.File`][os-file]
* [`fsx.TruncateFile`][fsx-truncate-file] is a file whose size can be
  changed in place, like [`os.File`][os-file]
* [`fsx.ChownFS`][fsx-chown-fs] changes the numeric owner and group of a file,
  like [`os.Chown`][os-chown], where a uid or gid of -1 means to not change
  that value
* [`fsx.SyncFS`][fsx-sync-fs] flushes any data a file system still holds with
  [`Sync`][fsx-sync-fs-sync], like `sync(2)`

[`fsx.SeekFile`][fsx-seek-file] isn't embedded into the other interfaces
because not every file is seekable, like pipes: callers should check for it and
fall back to reading sequentially when it isn't implemented.

[`fsx.TruncateFile`][fsx-truncate-file] isn't embedded into
[`fsx.File`][fsx-file] either, because third-party file systems may not
support resizing: callers should check for it and fall back to rewriting the
file. The files of the
provided implementations support it.

[`fsx.ChownFS`][fsx-chown-fs] isn't embedded into [`fsx.FS`][fsx-fs]: callers
should check for it before relying on ownership changes. The provided
implementations support it.

[`fsx.SyncFS`][fsx-sync-fs] is supported by [`SystemFS`][fsx-system-fs] and
[`MemoryFS`][fsx-memory-fs], but it isn't embedded into [`fsx.FS`][fsx-fs]
either, because not every file system can be flushed, like a network one:
callers should check for it and treat its absence as a successful no-op.

## Implementations

Three implementations are available:

* [`fsx.SystemFS(dir)`][fsx-system-fs] operates on the operating system's file
  system. Names are resolved inside `dir`, which works like a working
  directory, except that absolute paths are used as given. An empty `dir` means
  the current working directory of the process.
* [`fsx.RootFS(root)`][fsx-root-fs] adapts an [`os.Root`][os-root]. Operations
  are confined to the root using [`os.Root`][os-root] semantics. The caller
  retains ownership and must close it.
* [`fsx.ReadOnlyFS(fs)`][fsx-readonly-fs] wraps any implementation making it
  read-only. All write operations return an
  [`fsx.ErrReadOnly`][fsx-err-readonly].
* [`fsx.MemoryFS`][fsx-memory-fs] is an in-memory file system, meant mostly for
  writing tests of code that uses this package. Files are seeded with a map
  literal, like in [`testing/fstest.MapFS`][fstest-map-fs]:

```go
fsys := fsx.MemoryFS{
    "file.txt": {Data: []byte("contents")},
}
```

Besides `Data`, a [`MemoryFile`][fsx-memory-file] sets the `Mode`, `ModTime`,
`Uid` and `Gid` of the entry. Its access time starts as the modification time,
and is otherwise only changed by [`Chtimes`][fsx-chtimes-fs-chtimes].

Directories are implicit: a name of the form "dir/file" makes "dir" statable
as a directory.

Symbolic links are entries with the [`fs.ModeSymlink`][io-fs-mode-symlink] mode
bit and the link target as their data, and are followed by the read operations,
like [`Open`][fsx-memory-fs-open] and [`Stat`][io-fs-stat].
[`Link`][fsx-memory-fs-link] makes two names share the same entry, so writes
through either are seen by the other.

## Why?

This module was built to make [charm.land/turtle/coreutils](/coreutils/README.md)
possible. Read-only file systems aren't enough to implement utilities like
`touch`, `mkdir` or `cp`, while keeping an [`io/fs`][io-fs] compatible interface
allows the utilities to run isolated from the real file system, including on
tests.

[fsx-fs]: https://pkg.go.dev/charm.land/turtle/fsx#FS
[fsx-file]: https://pkg.go.dev/charm.land/turtle/fsx#File
[fsx-write-fs]: https://pkg.go.dev/charm.land/turtle/fsx#WriteFS
[fsx-chtimes-fs]: https://pkg.go.dev/charm.land/turtle/fsx#ChtimesFS
[fsx-chtimes-fs-chtimes]: https://pkg.go.dev/charm.land/turtle/fsx#ChtimesFS.Chtimes
[fsx-chmod-fs]: https://pkg.go.dev/charm.land/turtle/fsx#ChmodFS
[fsx-mkdir-fs]: https://pkg.go.dev/charm.land/turtle/fsx#MkdirFS
[fsx-remove-fs]: https://pkg.go.dev/charm.land/turtle/fsx#RemoveFS
[fsx-rename-fs]: https://pkg.go.dev/charm.land/turtle/fsx#RenameFS
[fsx-link-fs]: https://pkg.go.dev/charm.land/turtle/fsx#LinkFS
[fsx-symlink-fs]: https://pkg.go.dev/charm.land/turtle/fsx#SymlinkFS
[fsx-chown-fs]: https://pkg.go.dev/charm.land/turtle/fsx#ChownFS
[fsx-sync-fs]: https://pkg.go.dev/charm.land/turtle/fsx#SyncFS
[fsx-sync-fs-sync]: https://pkg.go.dev/charm.land/turtle/fsx#SyncFS.Sync
[fsx-seek-file]: https://pkg.go.dev/charm.land/turtle/fsx#SeekFile
[fsx-truncate-file]: https://pkg.go.dev/charm.land/turtle/fsx#TruncateFile
[fsx-atime]: https://pkg.go.dev/charm.land/turtle/fsx#Atime
[fsx-owner]: https://pkg.go.dev/charm.land/turtle/fsx#Owner
[fsx-system-fs]: https://pkg.go.dev/charm.land/turtle/fsx#SystemFS
[fsx-root-fs]: https://pkg.go.dev/charm.land/turtle/fsx#RootFS
[fsx-readonly-fs]: https://pkg.go.dev/charm.land/turtle/fsx#ReadOnlyFS
[fsx-err-readonly]: https://pkg.go.dev/charm.land/turtle/fsx#ErrReadOnly
[fsx-memory-fs]: https://pkg.go.dev/charm.land/turtle/fsx#MemoryFS
[fsx-memory-fs-open]: https://pkg.go.dev/charm.land/turtle/fsx#MemoryFS.Open
[fsx-memory-fs-link]: https://pkg.go.dev/charm.land/turtle/fsx#MemoryFS.Link
[fsx-memory-file]: https://pkg.go.dev/charm.land/turtle/fsx#MemoryFile
[io-fs]: https://pkg.go.dev/io/fs
[io-fs-fs]: https://pkg.go.dev/io/fs#FS
[io-fs-file-info]: https://pkg.go.dev/io/fs#FileInfo
[io-fs-mode-symlink]: https://pkg.go.dev/io/fs#ModeSymlink
[io-fs-stat]: https://pkg.go.dev/io/fs#Stat
[io-writer]: https://pkg.go.dev/io#Writer
[os-file]: https://pkg.go.dev/os#File
[os-chown]: https://pkg.go.dev/os#Chown
[os-root]: https://pkg.go.dev/os#Root
[fstest-map-fs]: https://pkg.go.dev/testing/fstest#MapFS
