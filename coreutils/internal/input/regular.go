package input

import (
	"io"
	"io/fs"

	"charm.land/turtle/coreutils/internal/ctxio"
)

// Regular returns the file under a reader returned by Open and its size, when
// it's a non-empty regular file. Sizes of zero are not trusted, as some
// special files report them.
func Regular(rc io.ReadCloser) (fs.File, int64, bool) {
	c, ok := rc.(ctxio.ReadCloser)
	if !ok {
		return nil, 0, false
	}
	f, ok := c.RC.(fs.File)
	if !ok {
		return nil, 0, false
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return nil, 0, false
	}
	return f, info.Size(), true
}
