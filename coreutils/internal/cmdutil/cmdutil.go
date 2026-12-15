// Package cmdutil helps the main packages of the core utilities.
package cmdutil

import (
	"context"
	"errors"
	"os"

	"charm.land/turtle/coreutils"
)

// Main runs the utility built by new against the process arguments, exiting
// the process with its status code.
func Main(new coreutils.NewFunc) {
	if code := run(new, os.Args[1:]); code != 0 {
		os.Exit(code)
	}
}

// MainAll runs the program built by new against the whole argument vector,
// including the name the process was invoked as, exiting the process with its
// status code. It serves a multi-call binary, which picks the utility to run
// by that name.
func MainAll(new coreutils.NewFunc) {
	if code := run(new, os.Args); code != 0 {
		os.Exit(code)
	}
}

// run executes the program built by new and returns its status code.
func run(new coreutils.NewFunc, args []string) int {
	return status(new(coreutils.SystemRuntime("")).Run(context.Background(), args...))
}

// status returns the status code a program error asks the process to exit
// with.
func status(err error) int {
	if exitErr, ok := errors.AsType[*coreutils.ExitError](err); ok {
		return exitErr.Code
	}
	if err != nil {
		return 1
	}
	return 0
}
