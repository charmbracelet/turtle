//go:build !darwin && !dragonfly && !freebsd && !linux && !netbsd && !openbsd && !windows

package tty

// resolve answers that there is no terminal where terminals can't be told
// apart, following the check of the internal/term package.
func (p *Prog) resolve(_ bool) (bool, string) {
	return false, ""
}
