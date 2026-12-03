//go:build !(linux || darwin || freebsd)

package cat

import "io"

// appendMode reports whether w is a file opened for appending, and whether
// that could be told, which it can't on this system.
func appendMode(io.Writer) (appending, known bool) {
	return false, false
}
