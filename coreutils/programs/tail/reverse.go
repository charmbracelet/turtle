package tail

import (
	"context"
	"errors"
	"io"
	"slices"

	"charm.land/turtle/coreutils/internal/backscan"
	"charm.land/turtle/coreutils/internal/textutil"
	"charm.land/turtle/fsx"
)

// errEnough stops the scan of tail -r once the last count lines are written.
var errEnough = errors.New("enough lines")

// reverse writes the lines of the input in reverse order, last line first,
// concatenated as they are read. With -n, only the last count lines are
// written. A regular file is read backwards, block by block.
func (p *Prog) reverse(ctx context.Context, r io.Reader, f fsx.SeekFile, opts options) error {
	delim := textutil.Delim(opts.zero)
	left := opts.count
	emit := func(line []byte) error {
		// The trailing delim ends the last line rather than starting an
		// empty one.
		if len(line) == 0 {
			return nil
		}
		if opts.countSet && left == 0 {
			return errEnough
		}
		left--
		return p.writeBytes(line)
	}
	var err error
	switch {
	case f != nil:
		size, serr := fileSize(f)
		if serr != nil {
			return serr
		}
		err = backscan.File(ctx, f, size, []byte{delim}, false, emit)
	case opts.countSet:
		lines, err := readLastLines(r, opts.count, delim)
		if err != nil {
			return err
		}
		for _, line := range slices.Backward(lines) {
			if err := p.writeBytes(line); err != nil {
				return err
			}
		}
		return nil
	default:
		data, rerr := io.ReadAll(r)
		if rerr != nil {
			return rerr
		}
		err = backscan.Data(ctx, data, []byte{delim}, false, emit)
	}
	if errors.Is(err, errEnough) {
		return nil
	}
	return err
}
