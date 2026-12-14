// Command fmt is a thin wrapper around the fmt core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/fmt"
)

func main() {
	cmdutil.Main(fmt.New)
}
