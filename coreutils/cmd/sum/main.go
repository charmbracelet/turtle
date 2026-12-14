// Command sum is a thin wrapper around the sum core utility.
package main

import (
	"charm.land/turtle/coreutils/internal/cmdutil"
	"charm.land/turtle/coreutils/programs/sum"
)

func main() {
	cmdutil.Main(sum.New)
}
