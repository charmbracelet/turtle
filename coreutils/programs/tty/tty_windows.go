//go:build windows

package tty

// resolve answers that there is no terminal on Windows, where the standard
// library has no way to name a console; the plain not-a-tty answer is
// preferred over an error.
func (p *Prog) resolve(_ bool) (bool, string) {
	return false, ""
}
