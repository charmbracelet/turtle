// Command look is a thin wrapper around the look core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/look"
)

func main() {
	cmdutil.Main(look.New)
}
