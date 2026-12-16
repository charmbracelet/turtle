package coreutils

import (
	"bytes"
	"io/fs"
	"strconv"
)

// parseUmask finds the Umask line in the contents of /proc/self/status.
func parseUmask(status []byte) (fs.FileMode, bool) {
	// Name is always the first line, but a leading Umask is cheap to handle.
	_, value, ok := bytes.Cut(status, []byte("\nUmask:"))
	if !ok {
		value, ok = bytes.CutPrefix(status, []byte("Umask:"))
	}
	if !ok {
		return 0, false
	}
	value, _, _ = bytes.Cut(value, []byte("\n"))
	mask, err := strconv.ParseUint(string(bytes.TrimSpace(value)), 8, 32)
	if err != nil || mask > 0o777 {
		return 0, false
	}
	return fs.FileMode(mask), true
}
