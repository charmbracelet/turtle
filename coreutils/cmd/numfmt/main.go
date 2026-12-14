// Command numfmt is a thin wrapper around the numfmt core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/numfmt"
)

func main() {
	cmdutil.Main(numfmt.New)
}
