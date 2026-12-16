package sed

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"charm.land/turtle/coreutils/internal/output"
	"charm.land/turtle/coreutils/internal/patherr"
	"charm.land/turtle/coreutils/internal/textutil"
)

// rfile is the reading state an R command keeps, to give one line of its
// file each time it runs.
type rfile struct {
	rd   *bufio.Reader
	done bool
}

// writeReader writes the contents of a file to the standard output. A file
// that is missing or can't be read is treated as an empty one, causing no
// error condition.
func (r *runner) writeReader(name string) error {
	if err := r.of.flush(); err != nil {
		return err // the file may be one the script writes
	}
	if name == devStdin {
		if r.p.Stdin == nil {
			return nil
		}
		content, err := io.ReadAll(r.p.Stdin)
		if err != nil {
			return nil // an unreadable stream is treated as an empty one
		}
		return r.write(textutil.TrimCRLF(string(content)))
	}
	if r.p.FS == nil {
		return nil
	}
	f, err := r.p.FS.Open(r.p.FsName(name))
	if err != nil {
		return nil
	}
	defer f.Close()
	content, err := io.ReadAll(f)
	if err != nil {
		return nil // an unreadable file is treated as an empty one
	}
	return r.write(textutil.TrimCRLF(string(content)))
}

// nextFileLine reads the next line of the file of an R command, keeping the
// reading state of every one of them. A file which is missing or exhausted
// has no line left to give.
func (r *runner) nextFileLine(c *command) (string, bool, error) {
	if err := r.of.flush(); err != nil {
		return "", false, err // the file may be one the script writes
	}
	state := r.rfiles[c]
	if state == nil {
		if r.rfiles == nil {
			r.rfiles = map[*command]*rfile{}
		}
		state = r.openFileLine(c.file)
		r.rfiles[c] = state
	}
	if state.done {
		return "", false, nil
	}
	line, _ := state.rd.ReadString('\n')
	if line == "" {
		state.done = true // at the end of the file, or reading it failed
		return "", false, nil
	}
	if text, ok := strings.CutSuffix(line, "\n"); ok {
		return textutil.TrimEOLCR(text, '\n') + "\n", true, nil
	}
	return line, true, nil
}

// openFileLine opens the file an R command reads its lines from, with the
// standard input used for its name.
func (r *runner) openFileLine(name string) *rfile {
	if name == devStdin {
		if r.p.Stdin == nil {
			return &rfile{done: true}
		}
		return &rfile{rd: bufio.NewReader(r.p.Stdin)}
	}
	if r.p.FS == nil {
		return &rfile{done: true}
	}
	f, err := r.p.FS.Open(r.p.FsName(name))
	if err != nil {
		return &rfile{done: true} // a missing file is an empty one
	}
	r.closers = append(r.closers, f)
	return &rfile{rd: bufio.NewReader(f)}
}

// outFiles holds the files written by the w and W commands and the w flag of
// the s command. They are created, truncating any existing contents, once for
// the whole program, however many input files the script runs over.
type outFiles struct {
	writers map[string]io.Writer
	files   []outFile
}

// outFile is a file the script writes, buffered.
type outFile struct {
	buf *bufio.Writer
	f   io.Closer
}

// openOutFiles creates the files the cmds write to. The names of the standard
// streams write to the streams of the runtime instead; the standard output is
// flushed by the run alone.
func (p *Prog) openOutFiles(ctx context.Context, cmds []*command, stdout *output.Writer) (*outFiles, error) {
	of := &outFiles{writers: map[string]io.Writer{}}
	for _, c := range cmds {
		var names []string
		if c.verb == 'w' || c.verb == 'W' {
			names = append(names, c.file)
		}
		if c.sub != nil && c.sub.file != "" {
			names = append(names, c.sub.file)
		}
		for _, name := range names {
			if name == "" {
				continue
			}
			if _, ok := of.writers[name]; ok {
				continue
			}
			switch name {
			case devStdout:
				of.writers[name] = stdout
				continue
			case devStderr:
				of.writers[name] = p.Stderr
				continue
			}
			f, err := output.Create(p.Runtime, ctx, name)
			if err != nil {
				// The ones already open are closed, so they don't leak.
				of.close()
				return nil, fmt.Errorf("can't create %s: %v", name, patherr.Unwrap(err))
			}
			buf := bufio.NewWriter(f)
			of.writers[name] = buf
			of.files = append(of.files, outFile{buf: buf, f: f})
		}
	}
	return of, nil
}

// flush writes out what the script wrote to the files, reporting the first
// failure.
func (of *outFiles) flush() error {
	var first error
	for _, f := range of.files {
		if err := f.buf.Flush(); err != nil && first == nil {
			first = writeError(err)
		}
	}
	return first
}

// close flushes and closes the files, reporting the first flush failure.
func (of *outFiles) close() error {
	err := of.flush()
	for _, f := range of.files {
		f.f.Close()
	}
	of.files = nil
	return err
}

func (r *runner) closeFiles() {
	for _, c := range r.closers {
		c.Close()
	}
	r.closers = nil
}

// writeTo appends a line to a file written by the script, followed by the
// separator when term is set.
func (r *runner) writeTo(name string, line []byte, term bool) error {
	w, ok := r.of.writers[name]
	if !ok {
		return fmt.Errorf("can't write to %s", name)
	}
	if _, err := w.Write(line); err != nil {
		return writeError(err)
	}
	if term {
		if _, err := io.WriteString(w, r.sep); err != nil {
			return writeError(err)
		}
	}
	return nil
}
