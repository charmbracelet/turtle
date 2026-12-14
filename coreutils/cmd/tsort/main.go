// Command tsort is a thin wrapper around the tsort core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/tsort"
)

func main() {
	cmdutil.Main(tsort.New)
}
