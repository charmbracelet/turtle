// Command bc is a thin wrapper around the bc core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/bc"
)

func main() {
	cmdutil.Main(bc.New)
}
