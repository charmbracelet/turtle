// Command b2sum is a thin wrapper around the b2sum core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/b2sum"
)

func main() {
	cmdutil.Main(b2sum.New)
}
