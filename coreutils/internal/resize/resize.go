// Package resize sets the size of a file opened for writing, in place when
// its file system can, rewriting it otherwise.
package resize

import (
	"io"
	"io/fs"
	"os"

	"charm.land/turtle/fsx"
)

// FS is what File needs of a file system.
type FS interface {
	fs.FS
	fsx.WriteFS
}

// The steps of File an [Error] names.
const (
	OpTruncate = "truncate"
	OpSeek     = "seek"
	OpRead     = "read"
	OpOpen     = "open"
	OpWrite    = "write"
)

// Error is a failure of File, at the step Op names, one of the Op
// constants.
type Error struct {
	Op  string
	Err error
}

func (e *Error) Error() string { return e.Err.Error() }

func (e *Error) Unwrap() error { return e.Err }

// File sets the size of f, the file name of fsys opened with flag, to size,
// leaving its offset there. A file which isn't both an [fsx.TruncateFile]
// and an [io.Seeker] is rewritten instead: its kept bytes are read back,
// then written, zero filled up to size, over the file closed and reopened
// truncating. The rewrite isn't atomic: a failure or a crash midway can
// leave the file shorter than size. File returns the file left open, nil
// when the reopen failed.
func File(fsys FS, name string, f fsx.File, flag int, size int64) (fsx.File, error) {
	if tf, ok := f.(interface {
		fsx.TruncateFile
		io.Seeker
	}); ok {
		if err := tf.Truncate(size); err != nil {
			return f, &Error{OpTruncate, err}
		}
		if _, err := tf.Seek(size, io.SeekStart); err != nil {
			return f, &Error{OpSeek, err}
		}
		return f, nil
	}
	kept, err := readPrefix(fsys, name, size)
	if err != nil {
		return f, &Error{OpRead, err}
	}
	_ = f.Close()
	f, err = fsys.OpenFile(name, flag&^(os.O_CREATE|os.O_EXCL)|os.O_TRUNC, 0)
	if err != nil {
		return nil, &Error{OpOpen, err}
	}
	if _, err := f.Write(kept); err != nil {
		return f, &Error{OpWrite, err}
	}
	if _, err := io.CopyN(f, zeros{}, size-int64(len(kept))); err != nil {
		return f, &Error{OpWrite, err}
	}
	return f, nil
}

// readPrefix reads at most n bytes of the file name.
func readPrefix(fsys fs.FS, name string, n int64) ([]byte, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

// zeros is an endless source of zeroes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
