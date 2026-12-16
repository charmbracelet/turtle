// Package shcoreutils provides a middleware for the mvdan/sh interpreter
// that runs the core utils commands of charm.land/turtle/coreutils.
//
// This is particularly useful to keep the max compability on Windows where
// these core utils are not available, unless when installed manually by the
// user.
package shcoreutils

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	turtle "charm.land/turtle/coreutils"
	"charm.land/turtle/coreutils/registry"

	shexpand "mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/interp"
)

// builtins are the utilities the interpreter provides itself, so they're left
// out of the commands it handles.
var builtins = []string{"echo", "false", "printf", "pwd", "test", "true"}

var commandBuilders = func() map[string]turtle.NewFunc {
	builders := registry.All()
	for _, name := range builtins {
		delete(builders, name)
	}
	return builders
}()

// nestedBuilders holds every utility, including the builtins above: the
// utilities invoking other programs go through Runtime.Exec rather than the
// builtin dispatch of the interpreter, so they still need them.
var nestedBuilders = registry.All()

type handler struct {
	next     interp.ExecHandlerFunc
	hc       interp.HandlerContext
	priority Priority
}

// Priority decides whether a command in the table runs as a Turtle utility
// or as the system executable.
type Priority uint8

const (
	// PriorityTurtle runs the Turtle implementations, shadowing the system
	// ones. It's the default.
	PriorityTurtle Priority = iota

	// PrioritySystem runs the system utility when it resolves in the PATH of
	// the command, falling back to Turtle otherwise.
	PrioritySystem

	// PriorityAuto runs Turtle on Windows, and the system utilities
	// elsewhere.
	PriorityAuto
)

// windowsIncompatible lists utilities whose namesakes on Windows are
// unrelated programs, so they always run as Turtle there, whatever the
// priority.
var windowsIncompatible = map[string]bool{
	"expand":  true,
	"find":    true,
	"sort":    true,
	"timeout": true,
}

// Option configures the middleware returned by [New].
type Option func(*config)

type config struct {
	priority Priority
}

// WithPriority sets which implementation runs when both are available.
func WithPriority(priority Priority) Option {
	return func(c *config) {
		c.priority = priority
	}
}

// New returns an [interp.ExecHandlerFunc] middleware configured with opts.
// It handles the core utils commands, excluding those shadowed by interpreter
// builtins. Use [WithPriority] to prefer the system implementations.
//
// Utilities which invoke other programs resolve those names through the same
// table, and run external programs through the remaining handler chain with
// the requested directory, environment, and streams.
func New(opts ...Option) func(interp.ExecHandlerFunc) interp.ExecHandlerFunc {
	c := config{priority: PriorityTurtle}
	for _, opt := range opts {
		opt(&c)
	}
	return func(next interp.ExecHandlerFunc) interp.ExecHandlerFunc {
		return func(ctx context.Context, args []string) error {
			program, programArgs := args[0], args[1:]
			build, ok := commandBuilders[program]
			if ok {
				hc := interp.HandlerCtx(ctx)
				if hc.Stdin == nil {
					hc.Stdin = nullReader{}
				}
				h := &handler{next: next, hc: hc, priority: c.priority}
				if h.preferSystem(program, hc.Dir, hc.Env) {
					return next(ctx, args)
				}
				rt := newRuntime(hc.Dir, lazyEnviron(hc.Env), hc.Stdin, hc.Stdout, hc.Stderr, h.exec)
				err := build(rt).Run(ctx, programArgs...)
				if err != nil {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					status := 1
					if exitErr, ok := errors.AsType[*turtle.ExitError](err); ok {
						status = exitErr.Code
					}
					return utilityError(err, status)
				}
				return nil
			}
			return next(ctx, args)
		}
	}
}

// preferSystem reports whether the named utility should run as the system
// executable found in the PATH of dir and env, instead of the Turtle one.
func (h *handler) preferSystem(name, dir string, env shexpand.Environ) bool {
	if h.priority == PriorityTurtle {
		return false
	}
	if runtime.GOOS == "windows" &&
		(h.priority == PriorityAuto || windowsIncompatible[name]) {
		return false
	}
	_, err := interp.LookPathDir(dir, env, name)
	return err == nil
}

func newRuntime(dir string, env turtle.EnvironFunc, stdin io.Reader, stdout, stderr io.Writer, exec turtle.ExecFunc) *turtle.Runtime {
	rt := turtle.SystemRuntime(dir)
	rt.Stdin, rt.Stdout, rt.Stderr = stdin, stdout, stderr
	rt.Environ = env
	rt.Exec = exec
	return rt
}

func (h *handler) exec(ctx context.Context, opts turtle.ExecOpts) (int, error) {
	dir := h.resolveDir(opts.Dir)
	env := shexpand.ListEnviron(opts.Env...)
	if build, ok := nestedBuilders[opts.Name]; ok &&
		!h.preferSystem(opts.Name, dir, env) {
		return h.runNested(ctx, build, opts)
	}

	hc := h.hc
	hc.Dir = dir
	hc.Env = env
	hc.Stdin = opts.Stdin
	if hc.Stdin == nil {
		hc.Stdin = nullReader{}
	}
	if opts.Stdout != nil {
		hc.Stdout = opts.Stdout
	}
	if opts.Stderr != nil {
		hc.Stderr = opts.Stderr
	}
	ctx = interp.WithHandlerContext(ctx, hc)
	args := append([]string{opts.Name}, opts.Args...)
	if err := h.next(ctx, args); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if code, ok := errors.AsType[interp.ExitStatus](err); ok {
			return int(code), nil
		}
		return 126, err
	}
	return 0, nil
}

func (h *handler) runNested(ctx context.Context, build turtle.NewFunc, opts turtle.ExecOpts) (int, error) {
	dir := h.resolveDir(opts.Dir)
	env := opts.Env
	if env == nil {
		env = []string{}
	}
	stdin, stdout, stderr := opts.Stdin, opts.Stdout, opts.Stderr
	if stdin == nil {
		stdin = nullReader{}
	}
	if stdout == nil {
		stdout = h.hc.Stdout
	}
	if stderr == nil {
		stderr = h.hc.Stderr
	}
	rt := newRuntime(dir, func() []string { return env }, stdin, stdout, stderr, h.exec)
	err := build(rt).Run(ctx, opts.Args...)
	if err == nil {
		return 0, nil
	}
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	if exitErr, ok := errors.AsType[*turtle.ExitError](err); ok {
		return exitErr.Code, exitErr.Err
	}
	return 1, err
}

func (h *handler) resolveDir(dir string) string {
	if dir == "" {
		return h.hc.Dir
	}
	if !filepath.IsAbs(dir) {
		return filepath.Join(h.hc.Dir, dir)
	}
	return dir
}

// lazyEnviron lists the environment of env only once it's asked for, as
// most utilities never read it.
// It assumes env doesn't change while the utility runs.
func lazyEnviron(env shexpand.Environ) turtle.EnvironFunc {
	return sync.OnceValue(func() []string { return environ(env) })
}

// environ lists the exported variables of env as "name=value" strings, with
// the innermost value of each name, like the environment of programs run by
// the interpreter.
func environ(env shexpand.Environ) []string {
	var entries []string
	index := make(map[string]int)
	env.Each(func(name string, vr shexpand.Variable) bool {
		i, seen := index[name]
		switch {
		case vr.IsSet() && vr.Exported && vr.Kind == shexpand.String:
			entry := name + "=" + vr.Str
			if seen {
				entries[i] = entry
			} else {
				index[name] = len(entries)
				entries = append(entries, entry)
			}
		case vr.IsSet() || !vr.Local:
			if seen {
				entries[i] = ""
				delete(index, name)
			}
		}
		return true
	})
	return slices.DeleteFunc(entries, func(s string) bool { return s == "" })
}
