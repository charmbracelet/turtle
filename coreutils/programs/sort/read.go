package sort

import (
	"bytes"
	"errors"
	"io"
)

const (
	minChunk = 64 * 1024
	maxChunk = 16 * 1024 * 1024
)

// text is an input read into chunks that are never reused: each one holds
// whole lines, delimiters included, except that the last line of the input
// may lack its delimiter.
type text struct {
	chunks [][]byte
	lines  int
}

// readText reads r whole. A line straddling the end of a chunk is moved to
// the next one, which is made big enough to hold it.
func readText(r io.Reader, delim byte) (text, error) {
	var t text
	size := minChunk
	buf := make([]byte, size)
	n, start := 0, 0
	for {
		if n == len(buf) {
			// Keep the complete lines, carrying the partial one over.
			if start > 0 {
				t.chunks = append(t.chunks, buf[:start:start])
			}
			partial := buf[start:n]
			size = min(size*2, maxChunk)
			next := make([]byte, max(size, 2*len(partial)))
			n = copy(next, partial)
			buf, start = next, 0
		}
		m, err := r.Read(buf[n:])
		if m > 0 {
			if i := bytes.LastIndexByte(buf[n:n+m], delim); i >= 0 {
				end := n + i + 1
				t.lines += bytes.Count(buf[start:end], []byte{delim})
				start = end
			}
			n += m
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return text{}, err
			}
			if start < n {
				t.lines++
			}
			if n > 0 {
				t.chunks = append(t.chunks, buf[:n:n])
			}
			return t, nil
		}
	}
}

// each calls fn with every line of the text, without its delimiter.
func (t text) each(delim byte, fn func(line []byte)) {
	for _, chunk := range t.chunks {
		for len(chunk) > 0 {
			i := bytes.IndexByte(chunk, delim)
			if i < 0 {
				fn(chunk)
				break
			}
			fn(chunk[:i:i])
			chunk = chunk[i+1:]
		}
	}
}

// reader returns a reader of the text.
func (t text) reader() io.Reader {
	rs := make([]io.Reader, len(t.chunks))
	for i, chunk := range t.chunks {
		rs[i] = bytes.NewReader(chunk)
	}
	return io.MultiReader(rs...)
}
