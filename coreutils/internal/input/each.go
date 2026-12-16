package input

import (
	"context"
	"errors"
	"io"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
)

// Each opens each input in turn and passes it to fn, closing it afterwards.
// Inputs which fail to open or to be processed are reported on w and
// skipped, then an exit error with code 1 is returned at the end. A write
// error or a done ctx stops it at once, and is returned unreported.
func Each(ctx context.Context, rt *coreutils.Runtime, w *output.Writer, inputs []Input, fn func(r io.ReadCloser, in Input) error) error {
	ok := true
	for _, in := range inputs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !in.Stdin && in.Name == "" {
			w.Errorf("invalid zero-length file name")
			ok = false
			continue
		}
		r, err := Open(rt, ctx, in)
		if err == nil {
			err = fn(r, in)
			r.Close()
		}
		if err == nil {
			continue
		}
		switch {
		case errors.As(err, new(*output.WriteError)):
			return err
		case ctx.Err() != nil:
			return ctx.Err()
		default:
			w.Errorf("%s: %v", in.Label(), patherr.Unwrap(err))
			ok = false
		}
	}
	if !ok {
		return &coreutils.ExitError{Code: 1}
	}
	return nil
}
