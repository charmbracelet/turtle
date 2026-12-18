// Package turtlebox implements the multi-call binary which bundles every core
// utility, choosing the one to run by the name it's invoked as.
package turtlebox

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/internal/getopt"
	"charm.land/turtle/coreutils/internal/stdopts"
	"charm.land/turtle/coreutils/registry"
)

// Prog is the multi-call binary program.
type Prog struct {
	*coreutils.Runtime

	news map[string]coreutils.NewFunc
}

// New returns a program bundling every utility of the registry.
func New(rt *coreutils.Runtime) coreutils.Program {
	return &Prog{Runtime: rt, news: registry.All()}
}

var (
	_ coreutils.Program = (*Prog)(nil)
	_ coreutils.NewFunc = New
)

// Run runs the bundled utility named by the first argument, which is the name
// the process was invoked as, or by the next one when it isn't a utility. The
// options of the binary itself are only taken before that name, so the ones
// below it belong to the utility.
func (p *Prog) Run(ctx context.Context, args ...string) error {
	name, rest := "turtlebox", args
	if len(args) > 0 {
		name, rest = utilityName(args[0]), args[1:]
	}
	if new, ok := lookup(p.news, name); ok {
		return p.run(ctx, new, rest)
	}
	if len(rest) > 0 {
		if new, ok := lookup(p.news, rest[0]); ok {
			return p.run(ctx, new, rest[1:])
		}
	}
	return p.describe(name, rest)
}

// run executes the utility built by new with a runtime which runs the programs
// it invokes through the bundle as well.
func (p *Prog) run(ctx context.Context, new coreutils.NewFunc, args []string) error {
	rt := *p.Runtime
	prog := &Prog{Runtime: &rt, news: p.news}
	if system := p.Runtime.Exec; system != nil {
		rt.Exec = func(ctx context.Context, opts coreutils.ExecOpts) (int, error) {
			return prog.exec(ctx, system, opts)
		}
	}
	return new(&rt).Run(ctx, args...)
}

// exec runs the utility named in opts in the bundle, with the working
// directory, environment and streams opts gives, and through the system
// execution otherwise. The status mirrors the one a process would exit with.
func (p *Prog) exec(ctx context.Context, system coreutils.ExecFunc, opts coreutils.ExecOpts) (int, error) {
	new, ok := lookup(p.news, opts.Name)
	if !ok || filepath.Base(opts.Name) != opts.Name {
		return system(ctx, opts)
	}
	child := *p.Runtime
	child.WorkingDir = joinDir(p.Runtime.WorkingDir, opts.Dir)
	child.Environ = func() []string { return opts.Env }
	child.Stdin = opts.Stdin
	if child.Stdin == nil {
		f, err := os.Open(os.DevNull)
		if err != nil {
			return 126, err
		}
		defer f.Close()
		child.Stdin = f
	}
	if opts.Stdout != nil {
		child.Stdout = opts.Stdout
	}
	if opts.Stderr != nil {
		child.Stderr = opts.Stderr
	}
	prog := &Prog{Runtime: &child, news: p.news}
	child.Exec = func(ctx context.Context, opts coreutils.ExecOpts) (int, error) {
		return prog.exec(ctx, system, opts)
	}
	err := new(&child).Run(ctx, opts.Args...)
	switch {
	case err == nil:
		return 0, nil
	case ctx.Err() != nil:
		// A canceled context is how the bundled utility was stopped, which a
		// signal reports for a process.
		return 125, ctx.Err()
	}
	if exitErr, ok := errors.AsType[*coreutils.ExitError](err); ok {
		return exitErr.Code, nil
	}
	return 1, err
}

// describe handles the arguments of a process which named no utility.
func (p *Prog) describe(prog string, args []string) error {
	if len(args) == 0 {
		if _, err := fmt.Fprint(p.Stdout, usage(prog)); err != nil {
			return stdopts.WriteExitError(1, err)
		}
		return &coreutils.ExitError{Code: 1}
	}
	done, err := stdopts.Check(p.Runtime, prog, usage(prog), options, args)
	if done || err != nil {
		return err
	}
	var opts flags
	rest, err := options.Parse(args, opts.set)
	if err != nil {
		return stdopts.UsageError(p.Runtime, prog, err)
	}
	switch {
	case opts.install && opts.uninstall:
		return stdopts.UsageError(p.Runtime, prog, errors.New("cannot combine --install and --uninstall"))
	case opts.install:
		if opts.dryRun {
			return stdopts.UsageError(p.Runtime, prog, errors.New("option --dry-run is only meaningful with --uninstall"))
		}
		dir, err := single(rest)
		if err != nil {
			return stdopts.UsageError(p.Runtime, prog, err)
		}
		return p.install(prog, dir, opts.symbolic, opts.force)
	case opts.uninstall:
		if opts.symbolic || opts.force {
			return stdopts.UsageError(p.Runtime, prog, errors.New("options --symbolic and --force are only meaningful with --install"))
		}
		dir, err := single(rest)
		if err != nil {
			return stdopts.UsageError(p.Runtime, prog, err)
		}
		return p.uninstall(prog, dir, opts.dryRun)
	case opts.list:
		if len(rest) > 0 {
			return stdopts.UsageError(p.Runtime, prog, fmt.Errorf("extra operand '%s'", rest[0]))
		}
		for _, name := range slices.Sorted(maps.Keys(p.news)) {
			if _, err := fmt.Fprintln(p.Stdout, name); err != nil {
				return stdopts.ReportWriteError(p.Runtime, prog, 1, err)
			}
		}
		return nil
	case opts.symbolic || opts.force || opts.dryRun:
		return stdopts.UsageError(p.Runtime, prog, errors.New("one of --install, --uninstall or --list is required"))
	case len(rest) > 0:
		stdopts.Errorf(p.Runtime, prog, "%s is not a utility", rest[0])
		stdopts.TryHelp(p.Runtime, prog)
		return &coreutils.ExitError{Code: 127}
	}
	return stdopts.UsageError(p.Runtime, prog, errors.New("missing a utility or an option"))
}

// single returns the only operand of rest, or the error of an extra one.
func single(rest []string) (string, error) {
	if len(rest) > 1 {
		return "", fmt.Errorf("extra operand '%s'", rest[1])
	}
	if len(rest) == 1 {
		return rest[0], nil
	}
	return "", nil
}

// flags holds the options the binary takes itself.
type flags struct {
	install   bool
	uninstall bool
	list      bool
	symbolic  bool
	force     bool
	dryRun    bool
}

// set records one option of the binary itself.
func (f *flags) set(opt rune, _ string) error {
	switch opt {
	case installOption:
		f.install = true
	case uninstallOption:
		f.uninstall = true
	case listOption:
		f.list = true
	case 's':
		f.symbolic = true
	case 'f':
		f.force = true
	case 'n':
		f.dryRun = true
	default:
		return getopt.InvalidOption(opt)
	}
	return nil
}

// The options without a short form, kept above the ranges of the utilities
// and of the standard options they share.
const (
	installOption rune = 0x200000 + iota
	uninstallOption
	listOption
)

// options holds the options the binary takes itself. The parsing stops at the
// first operand, which is the utility name.
var options = getopt.Set{
	InOrder: true,
	Long: map[string]rune{
		"install":   installOption,
		"uninstall": uninstallOption,
		"list":      listOption,
		"symbolic":  's',
		"force":     'f',
		"dry-run":   'n',
	},
}

// usageText is the help text of the binary, with a placeholder for its name.
const usageText = `Usage: %[1]s UTILITY [ARGUMENT]...
  or:  %[1]s OPTION
Run the bundled core utility UTILITY, or the one this program is invoked as,
with its ARGUMENTs.

      --install [DIR]
         link the bundled utilities into DIR, which defaults to the directory
         of this program
  -s, --symbolic
         install symbolic links instead of hard ones
  -f, --force
         replace the files which already exist when installing
      --uninstall [DIR]
         remove the links installed into DIR, leaving the others alone
  -n, --dry-run
         with --uninstall, list the links without removing them
      --list
         list the bundled utilities
` + stdopts.Tail

// usage returns the help text of the binary named prog.
func usage(prog string) string {
	return fmt.Sprintf(usageText, prog)
}

// utilityName returns the utility a process was invoked as, without its
// directory and, on Windows, without its executable extension.
func utilityName(arg0 string) string {
	name := filepath.Base(arg0)
	if runtime.GOOS == "windows" {
		name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	}
	return name
}

// lookup returns the constructor the bundle holds for the name of a utility,
// in the case the file names of the platform use.
func lookup(news map[string]coreutils.NewFunc, name string) (coreutils.NewFunc, bool) {
	if runtime.GOOS == "windows" {
		name = strings.ToLower(name)
	}
	new, ok := news[name]
	return new, ok
}

// joinDir resolves dir against workingDir, leaving absolute ones as they are
// and using workingDir for an empty one.
func joinDir(workingDir, dir string) string {
	switch {
	case dir == "":
		return workingDir
	case filepath.IsAbs(dir):
		return dir
	case workingDir == "":
		return dir
	default:
		return filepath.Join(workingDir, dir)
	}
}
