package zip

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"context"
	"errors"
	"hash/crc32"
	"io"
	"math"

	"charm.land/turtle/coreutils/internal/ctxio"
	"charm.land/turtle/coreutils/internal/zipcore"
)

// payloadBudget bounds the deflated bytes measure keeps in memory for all
// the entries of a run: the ones past it are deflated again when written.
const payloadBudget = 64 << 20

// errChanged reports an input which changed between its two reads.
var errChanged = errors.New("file changed while zipping")

// summary is what the first read of an input found: its checksum, its size
// stored and deflated, the method they choose, and the payload of that
// method, unless reread says the input is read again when written.
type summary struct {
	crc        uint32
	size       int64
	compressed int64
	method     uint16
	data       []byte
	reread     bool
}

// measure reads one gathered input before the archive is opened, so an
// unreadable one is skipped, reporting whether it could be read. Symbolic
// links always keep their target.
func (a *archiver) measure(ctx context.Context, e *entry) (summary, bool) {
	if e.symlink {
		target, err := a.rt.FS.ReadLink(e.fsName)
		if err != nil {
			a.failed = true
			a.warn("could not read the link %s", e.name)
			return summary{}, false
		}
		data := []byte(target)
		return summary{
			crc:        crc32.ChecksumIEEE(data),
			size:       int64(len(data)),
			compressed: int64(len(data)),
			method:     zip.Store,
			data:       data,
		}, true
	}
	file, err := a.rt.FS.Open(e.fsName)
	if err != nil {
		a.failed = true
		a.warn("could not open for reading: %s", e.name)
		return summary{}, false
	}
	defer file.Close()
	sum, err := a.measureFile(ctxio.NewReader(ctx, file), e.fi.Mode().IsRegular())
	if err != nil {
		if ctx.Err() == nil {
			a.failed = true
			a.warn("could not read: %s", e.name)
		}
		return summary{}, false
	}
	return sum, true
}

// measureFile streams one input to learn its checksum, its sizes and its
// method, keeping the deflated payload of a regular file while it fits in
// the budget: a stored one is just copied again when written. Other inputs,
// like pipes, can't be read twice, so their payload is always kept.
func (a *archiver) measureFile(r io.Reader, regular bool) (summary, error) {
	var raw []byte
	packed := &capture{limit: a.budget}
	if !regular {
		data, err := io.ReadAll(r)
		if err != nil {
			return summary{}, err
		}
		raw, r = data, bytes.NewReader(data)
		packed.limit = math.MaxInt
	}
	deflate := a.opts.level > 0
	out := io.Writer(io.Discard)
	if deflate {
		out = packed
	}
	sum, err := a.stream(r, out, deflate)
	if err != nil {
		return summary{}, err
	}
	sum.method = zip.Store
	if deflate && sum.size > 0 && sum.compressed < sum.size {
		sum.method = zip.Deflate
	} else {
		sum.compressed = sum.size
	}
	switch {
	case sum.method == zip.Deflate && !packed.over:
		sum.data = packed.buf
		if regular {
			a.budget -= cap(packed.buf)
		}
	case !regular:
		sum.data = raw
	case sum.size > 0:
		sum.reread = true
	}
	return sum, nil
}

// copyBuffer is the size of the chunks the inputs are read by.
const copyBuffer = 256 << 10

// stream reads r through the checksum, writing it to out deflated when
// deflate is set, or as is otherwise.
func (a *archiver) stream(r io.Reader, out io.Writer, deflate bool) (summary, error) {
	if a.buf == nil {
		a.buf = make([]byte, copyBuffer)
	}
	crc := crc32.NewIEEE()
	counted := &counter{w: out}
	dst := io.Writer(counted)
	if deflate {
		if a.deflater == nil {
			fw, err := flate.NewWriter(nil, a.opts.level)
			if err != nil {
				return summary{}, err
			}
			a.deflater = fw
		}
		a.deflater.Reset(counted)
		dst = a.deflater
	}
	var size int64
	for {
		n, err := r.Read(a.buf)
		if n > 0 {
			chunk := a.buf[:n]
			crc.Write(chunk)
			size += int64(n)
			if _, werr := dst.Write(chunk); werr != nil {
				return summary{}, werr
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return summary{}, err
		}
	}
	if deflate {
		if err := a.deflater.Close(); err != nil {
			return summary{}, err
		}
	}
	return summary{crc: crc.Sum32(), size: size, compressed: counted.n}, nil
}

// addEntry writes one entry to the archive with the checksum and sizes
// measure found, so its header needs no data descriptor, reading the input
// again when its contents weren't kept.
func (a *archiver) addEntry(ctx context.Context, zw *zip.Writer, w *write) error {
	e, sum := w.entry, &w.sum
	if e.fi.IsDir() {
		a.changed = true
		if a.opts.move {
			a.moved = append(a.moved, e)
		}
		hdr := &zip.FileHeader{Name: e.name + "/", Method: zip.Store, Modified: e.fi.ModTime()}
		hdr.SetMode(e.fi.Mode())
		if _, err := zw.CreateHeader(hdr); err != nil {
			return a.writeError(a.archive, err, 14)
		}
		a.report(w.verb, e.name+"/", 0, 0)
		return nil
	}

	hdr := &zip.FileHeader{
		Name:               e.name,
		Method:             sum.method,
		Modified:           e.fi.ModTime(),
		CRC32:              sum.crc,
		CompressedSize64:   uint64(sum.compressed),
		UncompressedSize64: uint64(sum.size),
	}
	hdr.SetMode(e.fi.Mode())
	zipcore.DOSTime(hdr, e.fi.ModTime())
	fw, err := zw.CreateRaw(hdr)
	if err != nil {
		return a.writeError(a.archive, err, 14)
	}
	if err := a.writePayload(ctx, fw, e, sum); err != nil {
		return err
	}
	a.changed = true
	if a.opts.move {
		a.moved = append(a.moved, e)
	}
	a.size += uint64(sum.size)
	a.compressed += uint64(sum.compressed)
	a.report(w.verb, e.name, sum.size, sum.compressed)
	return nil
}

// writePayload writes the payload measure kept for one entry to fw, or
// streams the input again, copied or deflated, checking it's still what
// measure found.
func (a *archiver) writePayload(ctx context.Context, fw io.Writer, e *entry, sum *summary) error {
	if !sum.reread {
		if _, err := fw.Write(sum.data); err != nil {
			return a.writeError(a.archive, err, 14)
		}
		return nil
	}
	file, err := a.rt.FS.Open(e.fsName)
	if err != nil {
		return a.inputError(ctx, e.name, err)
	}
	defer file.Close()
	written := &errWriter{w: fw}
	got, err := a.stream(ctxio.NewReader(ctx, file), written, sum.method == zip.Deflate)
	if written.err != nil {
		return a.writeError(a.archive, written.err, 14)
	}
	if err != nil {
		return a.inputError(ctx, e.name, err)
	}
	if got.crc != sum.crc || got.size != sum.size || got.compressed != sum.compressed {
		return a.writeError(e.name, errChanged, 18)
	}
	return nil
}

// inputError reports the failure of reading an input again, unless the run
// was cancelled, which returns the context error alone.
func (a *archiver) inputError(ctx context.Context, name string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return a.writeError(name, err, 18)
}

// counter counts the bytes written through it.
type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// errWriter remembers the error of its writer, telling archive write
// failures apart from input read failures.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) Write(p []byte) (int, error) {
	n, err := e.w.Write(p)
	if err != nil && e.err == nil {
		e.err = err
	}
	return n, err
}

// capture keeps the bytes written to it until they pass limit, then drops
// them and only counts.
type capture struct {
	buf   []byte
	limit int
	over  bool
}

func (c *capture) Write(p []byte) (int, error) {
	if c.over {
		return len(p), nil
	}
	need := len(c.buf) + len(p)
	if need > c.limit {
		c.over, c.buf = true, nil
		return len(p), nil
	}
	if need > cap(c.buf) {
		// Grown by hand so the capacity never passes the limit.
		grown := make([]byte, len(c.buf), min(max(2*cap(c.buf), need, 4<<10), c.limit))
		copy(grown, c.buf)
		c.buf = grown
	}
	c.buf = append(c.buf, p...)
	return len(p), nil
}
