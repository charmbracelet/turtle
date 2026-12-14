// Command tty is a thin wrapper around the tty core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/tty"
)

func main() {
	cmdutil.Main(tty.New)
}
