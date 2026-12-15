// Command turtlebox bundles every core utility into a single binary, choosing
// the one to run by the name it was invoked as.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/turtlebox"
)

func main() {
	cmdutil.MainAll(turtlebox.New)
}
